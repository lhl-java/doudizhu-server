package table

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"doudizhu_server/internal/platform"
	"doudizhu_server/internal/rules"
	"doudizhu_server/pb"

	"google.golang.org/protobuf/proto"
)

// ClientSink receives outgoing protobuf notifications for a connected player.
type ClientSink interface {
	Send(msg proto.Message) error
}

type TierConfig struct {
	TierID    uint32 `json:"tier_id"`
	Name      string `json:"name"`
	BaseScore int64  `json:"base_score"`
	MinBeans  int64  `json:"min_beans"`
	Mode      string `json:"mode"`
}

func DefaultTiers() []TierConfig {
	return []TierConfig{
		{TierID: 1, Name: "青云新手场", BaseScore: 100, MinBeans: 1000, Mode: "classic"},
		{TierID: 2, Name: "玉清进阶场", BaseScore: 500, MinBeans: 5000, Mode: "classic"},
		{TierID: 3, Name: "紫霄大师场", BaseScore: 2000, MinBeans: 20000, Mode: "ranked"},
	}
}

type Seat struct {
	Index           int32
	PlayerID        uint64
	Nickname        string
	CharacterID     string
	CostumeID       string
	Beans           int64
	Ready           bool
	Online          bool
	Trusteeship     bool
	Hand            []uint32
	BidScore        int32
	DoubleChoice    pb.DoubleChoice
	DoubleActed     bool
	LastActionCards []uint32
	LastActionPass  bool
	PlayCount       int
	Sink            ClientSink
}

type Table struct {
	mu              sync.Mutex
	ID              uint64
	RoomCode        string
	Mode            pb.RoomMode
	TierID          uint32
	RoundNo         uint32
	Phase           pb.TablePhase
	BaseScore       int64
	Multiplier      int32
	HighestBid      int32
	HighestBidSeat  int32
	BidTurnsTaken   int
	FirstBidSeat    int32
	LandlordSeat    int32
	CurrentTurnSeat int32
	LastPlaySeat    int32
	LastPlayEval    rules.Evaluation
	LastPlayCards   []uint32
	PassStreak      int
	BottomCards     []uint32
	BombCount       int32
	RocketCount     int32
	TurnDeadlineMs  int64
	DeckSeed        int64
	Seats           [3]*Seat
	bridge          platform.Bridge
}

type Manager struct {
	mu           sync.Mutex
	nextTableID  uint64
	tables       map[uint64]*Table
	byRoomCode   map[string]uint64
	playerTable  map[uint64]uint64
	tiers        map[uint32]TierConfig
	bridge       platform.Bridge
	deckSeedNext int64 // 0 => crypto/rand; non-zero => deterministic seed for tests
}

func NewManager(bridge platform.Bridge) *Manager {
	tiers := make(map[uint32]TierConfig)
	for _, tc := range DefaultTiers() {
		tiers[tc.TierID] = tc
	}
	return &Manager{
		nextTableID: 10001,
		tables:      make(map[uint64]*Table),
		byRoomCode:  make(map[string]uint64),
		playerTable: make(map[uint64]uint64),
		tiers:       tiers,
		bridge:      bridge,
	}
}

// SetDeterministicSeed forces predictable shuffles for automated tests.
func (m *Manager) SetDeterministicSeed(seed int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deckSeedNext = seed
}

func (m *Manager) ListTiers() []TierConfig {
	return DefaultTiers()
}

type RoomSummary struct {
	TableID     uint64 `json:"table_id"`
	RoomCode    string `json:"room_code,omitempty"`
	Mode        string `json:"mode"`
	TierID      uint32 `json:"tier_id"`
	BaseScore   int64  `json:"base_score"`
	PlayerCount int    `json:"player_count"`
	Phase       string `json:"phase"`
}

func (m *Manager) ListActiveTables() []RoomSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RoomSummary, 0, len(m.tables))
	for _, tbl := range m.tables {
		tbl.mu.Lock()
		cnt := 0
		for _, s := range tbl.Seats {
			if s != nil {
				cnt++
			}
		}
		out = append(out, RoomSummary{
			TableID:     tbl.ID,
			RoomCode:    tbl.RoomCode,
			Mode:        tbl.Mode.String(),
			TierID:      tbl.TierID,
			BaseScore:   tbl.BaseScore,
			PlayerCount: cnt,
			Phase:       tbl.Phase.String(),
		})
		tbl.mu.Unlock()
	}
	return out
}

// MatchOrCreateClassic finds an open classic/ranked waiting table (or the player's
// existing active table for reconnect) and returns its tableID + HMAC ticket.
func (m *Manager) MatchOrCreateClassic(playerID uint64, tierID uint32) (uint64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existingID, ok := m.playerTable[playerID]; ok {
		if tbl, exists := m.tables[existingID]; exists {
			return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 15*time.Minute), nil
		}
		delete(m.playerTable, playerID)
	}

	tc, ok := m.tiers[tierID]
	if !ok {
		tc = m.tiers[1]
	}

	for _, tbl := range m.tables {
		tbl.mu.Lock()
		canJoin := tbl.Mode != pb.RoomMode_ROOM_MODE_FRIEND &&
			tbl.TierID == tc.TierID &&
			tbl.Phase == pb.TablePhase_PHASE_WAITING &&
			tbl.freeSeatLocked() >= 0
		tbl.mu.Unlock()
		if canJoin {
			return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 15*time.Minute), nil
		}
	}

	mode := pb.RoomMode_ROOM_MODE_CLASSIC
	if tc.Mode == "ranked" {
		mode = pb.RoomMode_ROOM_MODE_RANKED
	}
	tbl := m.newTableLocked(mode, tc.TierID, tc.BaseScore, "")
	return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 15*time.Minute), nil
}

// CreateFriendRoom allocates a private 3-player table with a 6-digit room code.
func (m *Manager) CreateFriendRoom(playerID uint64, baseScore int64) (uint64, string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if baseScore <= 0 {
		baseScore = 100
	}
	code := m.allocateRoomCodeLocked()
	tbl := m.newTableLocked(pb.RoomMode_ROOM_MODE_FRIEND, 0, baseScore, code)
	ticket := m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute)
	return tbl.ID, code, ticket, nil
}

// LookupFriendRoom resolves a 6-digit room code and issues an entry ticket.
func (m *Manager) LookupFriendRoom(playerID uint64, roomCode string) (uint64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byRoomCode[roomCode]
	if !ok {
		return 0, "", errors.New("friend room not found")
	}
	return id, m.bridge.IssueTicket(playerID, id, 30*time.Minute), nil
}

func (m *Manager) newTableLocked(mode pb.RoomMode, tierID uint32, baseScore int64, roomCode string) *Table {
	id := m.nextTableID
	m.nextTableID++
	seed := m.deckSeedNext
	if seed != 0 {
		m.deckSeedNext++
	}
	tbl := &Table{
		ID:              id,
		RoomCode:        roomCode,
		Mode:            mode,
		TierID:          tierID,
		Phase:           pb.TablePhase_PHASE_WAITING,
		BaseScore:       baseScore,
		Multiplier:      1,
		LandlordSeat:    -1,
		CurrentTurnSeat: -1,
		LastPlaySeat:    -1,
		HighestBidSeat:  -1,
		DeckSeed:        seed,
		bridge:          m.bridge,
	}
	m.tables[id] = tbl
	if roomCode != "" {
		m.byRoomCode[roomCode] = id
	}
	return tbl
}

func (m *Manager) allocateRoomCodeLocked() string {
	for i := 0; i < 100; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(900000))
		if err != nil {
			continue
		}
		code := fmt.Sprintf("%06d", 100000+n.Int64())
		if _, used := m.byRoomCode[code]; !used {
			return code
		}
	}
	return fmt.Sprintf("%06d", m.nextTableID%1000000)
}

func (m *Manager) EnterTable(ctx context.Context, req *pb.EnterTableReq, sink ClientSink) (*Table, int32, *pb.TableSnapshotNotify, error) {
	if req.GetPlayerId() == 0 {
		return nil, -1, nil, errors.New("player_id is required")
	}

	m.mu.Lock()
	var tbl *Table
	if req.GetTableId() != 0 {
		tbl = m.tables[req.GetTableId()]
	} else if req.GetRoomCode() != "" {
		if id, ok := m.byRoomCode[req.GetRoomCode()]; ok {
			tbl = m.tables[id]
		}
	} else if id, ok := m.playerTable[req.GetPlayerId()]; ok {
		tbl = m.tables[id]
	} else {
		// Quick auto-assign into open classic table
		tierID := req.GetTierId()
		if tierID == 0 {
			tierID = 1
		}
		tc, ok := m.tiers[tierID]
		if !ok {
			tc = m.tiers[1]
		}
		for _, candidate := range m.tables {
			candidate.mu.Lock()
			okJoin := candidate.Mode != pb.RoomMode_ROOM_MODE_FRIEND &&
				candidate.TierID == tc.TierID &&
				candidate.Phase == pb.TablePhase_PHASE_WAITING &&
				candidate.freeSeatLocked() >= 0
			candidate.mu.Unlock()
			if okJoin {
				tbl = candidate
				break
			}
		}
		if tbl == nil {
			tbl = m.newTableLocked(pb.RoomMode_ROOM_MODE_CLASSIC, tc.TierID, tc.BaseScore, "")
		}
	}
	m.mu.Unlock()

	if tbl == nil {
		return nil, -1, nil, errors.New("table not found")
	}
	if err := m.bridge.VerifyTicket(req.GetTicket(), req.GetPlayerId(), tbl.ID); err != nil {
		return nil, -1, nil, fmt.Errorf("ticket rejected: %w", err)
	}

	beans, err := m.bridge.LoadBeans(ctx, req.GetPlayerId())
	if err != nil {
		return nil, -1, nil, err
	}

	tbl.mu.Lock()
	// Check reconnect to existing seat first
	seatIdx := tbl.findPlayerSeatLocked(req.GetPlayerId())
	if seatIdx >= 0 {
		seat := tbl.Seats[seatIdx]
		seat.Online = true
		seat.Sink = sink
		seat.Beans = beans
		if req.GetNickname() != "" {
			seat.Nickname = req.GetNickname()
		}
		snap := tbl.buildSnapshotLocked(seatIdx)
		tbl.broadcastSnapshotsExceptLocked(seatIdx)
		tbl.mu.Unlock()
		return tbl, seatIdx, snap, nil
	}

	if tbl.Phase != pb.TablePhase_PHASE_WAITING {
		tbl.mu.Unlock()
		return nil, -1, nil, errors.New("table round already in progress")
	}
	seatIdx = tbl.freeSeatLocked()
	if seatIdx < 0 {
		tbl.mu.Unlock()
		return nil, -1, nil, errors.New("table is full (3/3)")
	}

	nick := req.GetNickname()
	if nick == "" {
		nick = fmt.Sprintf("道友%d", req.GetPlayerId()%10000)
	}
	charID := req.GetCharacterId()
	if charID == "" {
		defaults := []string{"daotong", "taohua", "hulu"}
		charID = defaults[seatIdx%3]
	}
	costumeID := req.GetCostumeId()
	if costumeID == "" {
		costumeID = "default"
	}

	tbl.Seats[seatIdx] = &Seat{
		Index:       seatIdx,
		PlayerID:    req.GetPlayerId(),
		Nickname:    nick,
		CharacterID: charID,
		CostumeID:   costumeID,
		Beans:       beans,
		Ready:       true, // auto-ready on entry for fast multiplayer flow; ReadyReq can toggle
		Online:      true,
		BidScore:    -1,
		Sink:        sink,
	}

	m.mu.Lock()
	m.playerTable[req.GetPlayerId()] = tbl.ID
	m.mu.Unlock()

	snap := tbl.buildSnapshotLocked(seatIdx)
	tbl.broadcastSnapshotsExceptLocked(seatIdx)
	tbl.mu.Unlock()
	return tbl, seatIdx, snap, nil
}

// TryStartIfReady starts a new round once all 3 seats are occupied and ready.
// Called by the transport layer immediately after sending EnterTableResp so
// the 3rd joining client always receives EnterTableResp before DealCardsNotify.
func (t *Table) TryStartIfReady() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Phase == pb.TablePhase_PHASE_WAITING && t.allThreeReadyLocked() {
		t.startRoundLocked()
	}
}

func (m *Manager) Disconnect(tbl *Table, playerID uint64, sink ClientSink) {
	if tbl == nil {
		return
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	idx := tbl.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return
	}
	seat := tbl.Seats[idx]
	// Ignore stale connection close if player already reconnected with a newer sink.
	if seat.Sink != sink {
		return
	}
	seat.Online = false
	seat.Sink = nil
	if tbl.Phase == pb.TablePhase_PHASE_WAITING {
		// Free seat immediately if round hasn't started.
		tbl.Seats[idx] = nil
		m.mu.Lock()
		delete(m.playerTable, playerID)
		m.mu.Unlock()
	} else {
		// In active round, keep seat occupied for reconnect and enable trusteeship.
		seat.Trusteeship = true
	}
	tbl.broadcastSnapshotsExceptLocked(-1)
}

func (m *Manager) LeaveTable(tbl *Table, playerID uint64) error {
	if tbl == nil {
		return errors.New("not in a table")
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	idx := tbl.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return nil
	}
	if tbl.Phase != pb.TablePhase_PHASE_WAITING && tbl.Phase != pb.TablePhase_PHASE_SETTLED {
		return errors.New("cannot leave mid-round; disconnect will preserve seat for reconnect")
	}
	tbl.Seats[idx] = nil
	m.mu.Lock()
	delete(m.playerTable, playerID)
	m.mu.Unlock()
	tbl.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) SetReady(playerID uint64, ready bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	if t.Phase != pb.TablePhase_PHASE_WAITING && t.Phase != pb.TablePhase_PHASE_SETTLED {
		return errors.New("round already running")
	}
	if t.Phase == pb.TablePhase_PHASE_SETTLED {
		t.Phase = pb.TablePhase_PHASE_WAITING
	}
	t.Seats[idx].Ready = ready
	t.broadcastSnapshotsExceptLocked(-1)
	if t.allThreeReadyLocked() {
		t.startRoundLocked()
	}
	return nil
}

func (t *Table) SetTrusteeship(playerID uint64, enabled bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	t.Seats[idx].Trusteeship = enabled
	t.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) HandleBid(playerID uint64, score int32) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Phase != pb.TablePhase_PHASE_BIDDING {
		return errors.New("table is not in bidding phase")
	}
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 || idx != t.CurrentTurnSeat {
		return errors.New("not your turn to bid")
	}
	if score < 0 || score > 3 {
		return errors.New("bid score must be 0..3")
	}
	if score > 0 && score <= t.HighestBid {
		return fmt.Errorf("bid score %d must exceed current highest bid %d", score, t.HighestBid)
	}

	seat := t.Seats[idx]
	seat.BidScore = score
	t.BidTurnsTaken++
	if score > t.HighestBid {
		t.HighestBid = score
		t.HighestBidSeat = idx
	}

	landlordConfirmed := false
	if score == 3 || t.BidTurnsTaken >= 3 {
		if t.HighestBidSeat < 0 {
			// All three passed: assign first bidder with bid 1 to guarantee round progress.
			t.HighestBid = 1
			t.HighestBidSeat = t.FirstBidSeat
		}
		landlordConfirmed = true
		t.LandlordSeat = t.HighestBidSeat
		t.Multiplier = t.HighestBid
		ll := t.Seats[t.LandlordSeat]
		ll.Hand = append(ll.Hand, t.BottomCards...)
		rules.SortCardsDesc(ll.Hand)
		t.Phase = pb.TablePhase_PHASE_DOUBLING
		t.CurrentTurnSeat = -1
		t.TurnDeadlineMs = time.Now().Add(15 * time.Second).UnixMilli()
	} else {
		t.CurrentTurnSeat = (t.CurrentTurnSeat + 1) % 3
		t.TurnDeadlineMs = time.Now().Add(15 * time.Second).UnixMilli()
	}

	notify := &pb.BidNotify{
		TableId:            t.ID,
		SeatIndex:          idx,
		Score:              score,
		HighestBid:         t.HighestBid,
		LandlordConfirmed:  landlordConfirmed,
		LandlordSeat:       t.LandlordSeat,
		Multiplier:         t.Multiplier,
		NextTurnSeat:       t.CurrentTurnSeat,
		Phase:              t.Phase,
		TurnDeadlineUnixMs: t.TurnDeadlineMs,
	}
	if landlordConfirmed {
		notify.BottomCards = append([]uint32(nil), t.BottomCards...)
	}
	t.broadcastLocked(notify)
	if landlordConfirmed {
		// Send updated snapshot so landlord receives full 20-card hand and others see hand_count=20.
		t.broadcastSnapshotsExceptLocked(-1)
	}
	return nil
}

func (t *Table) HandleDouble(playerID uint64, choice pb.DoubleChoice) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Phase != pb.TablePhase_PHASE_DOUBLING {
		return errors.New("table is not in doubling phase")
	}
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	seat := t.Seats[idx]
	if seat.DoubleActed {
		return errors.New("already submitted double choice")
	}
	seat.DoubleChoice = choice
	seat.DoubleActed = true
	switch choice {
	case pb.DoubleChoice_DOUBLE_X2:
		t.Multiplier *= 2
	case pb.DoubleChoice_DOUBLE_SUPER_X4:
		t.Multiplier *= 4
	}

	allDone := true
	for _, s := range t.Seats {
		if s != nil && !s.DoubleActed {
			allDone = false
			break
		}
	}
	if allDone {
		t.Phase = pb.TablePhase_PHASE_PLAYING
		t.CurrentTurnSeat = t.LandlordSeat
		t.LastPlaySeat = -1
		t.LastPlayEval = rules.Evaluation{}
		t.LastPlayCards = nil
		t.PassStreak = 0
		t.TurnDeadlineMs = time.Now().Add(25 * time.Second).UnixMilli()
	}

	t.broadcastLocked(&pb.DoubleNotify{
		TableId:            t.ID,
		SeatIndex:          idx,
		Choice:             choice,
		Multiplier:         t.Multiplier,
		AllDone:            allDone,
		NextTurnSeat:       t.CurrentTurnSeat,
		Phase:              t.Phase,
		TurnDeadlineUnixMs: t.TurnDeadlineMs,
	})
	return nil
}

func (t *Table) HandlePlay(ctx context.Context, playerID uint64, req *pb.PlayCardsReq) (*pb.PlayCardsResp, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Phase != pb.TablePhase_PHASE_PLAYING {
		return &pb.PlayCardsResp{Ok: false, ErrMsg: "table is not in playing phase"}, nil
	}
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 || idx != t.CurrentTurnSeat {
		return &pb.PlayCardsResp{Ok: false, ErrMsg: "not your turn"}, nil
	}
	seat := t.Seats[idx]
	isFreeLead := t.LastPlaySeat == -1 || t.LastPlaySeat == idx

	if req.GetPass() {
		if isFreeLead {
			return &pb.PlayCardsResp{Ok: false, ErrMsg: "cannot pass when leading a trick"}, nil
		}
		seat.LastActionPass = true
		seat.LastActionCards = nil
		t.PassStreak++
		nextSeat := (idx + 1) % 3
		isNewTrick := false
		if t.PassStreak >= 2 {
			isNewTrick = true
			t.PassStreak = 0
			t.LastPlaySeat = -1
			t.LastPlayEval = rules.Evaluation{}
			t.LastPlayCards = nil
		}
		t.CurrentTurnSeat = nextSeat
		t.TurnDeadlineMs = time.Now().Add(25 * time.Second).UnixMilli()
		t.broadcastLocked(&pb.PlayCardsNotify{
			TableId:            t.ID,
			SeatIndex:          idx,
			Pass:               true,
			HandType:           pb.HandType_HAND_PASS,
			RemainingCount:     int32(len(seat.Hand)),
			Multiplier:         t.Multiplier,
			NextTurnSeat:       t.CurrentTurnSeat,
			IsNewTrick:         isNewTrick,
			TurnDeadlineUnixMs: t.TurnDeadlineMs,
		})
		return &pb.PlayCardsResp{Ok: true, HandType: pb.HandType_HAND_PASS}, nil
	}

	cards := append([]uint32(nil), req.GetCards()...)
	if !rules.ContainsAll(seat.Hand, cards) {
		return &pb.PlayCardsResp{Ok: false, ErrMsg: "cards not in hand"}, nil
	}
	eval := rules.Classify(cards)
	if eval.Type == pb.HandType_HAND_INVALID {
		return &pb.PlayCardsResp{Ok: false, ErrMsg: "invalid card combination"}, nil
	}
	if !isFreeLead && !rules.CanBeat(t.LastPlayEval, eval) {
		return &pb.PlayCardsResp{Ok: false, ErrMsg: "played cards do not beat previous hand"}, nil
	}

	rules.SortCardsDesc(cards)
	seat.Hand = rules.RemoveCards(seat.Hand, cards)
	seat.LastActionPass = false
	seat.LastActionCards = cards
	seat.PlayCount++
	t.LastPlaySeat = idx
	t.LastPlayEval = eval
	t.LastPlayCards = cards
	t.PassStreak = 0

	if eval.Type == pb.HandType_HAND_BOMB {
		t.BombCount++
		t.Multiplier *= 2
	} else if eval.Type == pb.HandType_HAND_ROCKET {
		t.RocketCount++
		t.Multiplier *= 2
	}

	roundEnded := len(seat.Hand) == 0
	nextSeat := (idx + 1) % 3
	if roundEnded {
		nextSeat = -1
	}
	t.CurrentTurnSeat = nextSeat
	t.TurnDeadlineMs = time.Now().Add(25 * time.Second).UnixMilli()

	t.broadcastLocked(&pb.PlayCardsNotify{
		TableId:            t.ID,
		SeatIndex:          idx,
		Pass:               false,
		Cards:              cards,
		HandType:           eval.Type,
		RemainingCount:     int32(len(seat.Hand)),
		Multiplier:         t.Multiplier,
		NextTurnSeat:       nextSeat,
		IsNewTrick:         false,
		TurnDeadlineUnixMs: t.TurnDeadlineMs,
	})

	if roundEnded {
		t.settleRoundLocked(ctx, idx)
	}
	return &pb.PlayCardsResp{Ok: true, HandType: eval.Type}, nil
}

func (t *Table) startRoundLocked() {
	t.RoundNo++
	t.Phase = pb.TablePhase_PHASE_BIDDING
	t.Multiplier = 1
	t.HighestBid = 0
	t.HighestBidSeat = -1
	t.BidTurnsTaken = 0
	t.LandlordSeat = -1
	t.LastPlaySeat = -1
	t.LastPlayEval = rules.Evaluation{}
	t.LastPlayCards = nil
	t.PassStreak = 0
	t.BombCount = 0
	t.RocketCount = 0

	deck := rules.NewShuffledDeck(t.DeckSeed)
	if t.DeckSeed != 0 {
		t.DeckSeed++
	}
	t.FirstBidSeat = int32((t.RoundNo - 1) % 3)
	t.CurrentTurnSeat = t.FirstBidSeat
	t.TurnDeadlineMs = time.Now().Add(15 * time.Second).UnixMilli()

	for i := 0; i < 3; i++ {
		hand := append([]uint32(nil), deck[i*17:(i+1)*17]...)
		rules.SortCardsDesc(hand)
		s := t.Seats[i]
		s.Hand = hand
		s.BidScore = -1
		s.DoubleChoice = pb.DoubleChoice_DOUBLE_NONE
		s.DoubleActed = false
		s.LastActionCards = nil
		s.LastActionPass = false
		s.PlayCount = 0
		s.Ready = false
	}
	t.BottomCards = append([]uint32(nil), deck[51:54]...)
	rules.SortCardsDesc(t.BottomCards)

	for i := 0; i < 3; i++ {
		s := t.Seats[i]
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(&pb.DealCardsNotify{
				TableId:            t.ID,
				RoundNo:            t.RoundNo,
				MySeat:             int32(i),
				MyHand:             append([]uint32(nil), s.Hand...),
				FirstBidSeat:       t.FirstBidSeat,
				BaseScore:          t.BaseScore,
				TurnDeadlineUnixMs: t.TurnDeadlineMs,
			})
		}
	}
}

func (t *Table) settleRoundLocked(ctx context.Context, winnerSeat int32) {
	t.Phase = pb.TablePhase_PHASE_SETTLED
	t.CurrentTurnSeat = -1

	landlordWon := winnerSeat == t.LandlordSeat
	spring := false
	antiSpring := false
	if landlordWon {
		spring = true
		for i := int32(0); i < 3; i++ {
			if i != t.LandlordSeat && t.Seats[i].PlayCount > 0 {
				spring = false
				break
			}
		}
	} else {
		if t.Seats[t.LandlordSeat].PlayCount <= 1 {
			antiSpring = true
		}
	}
	if spring || antiSpring {
		t.Multiplier *= 2
	}

	unitDelta := t.BaseScore * int64(t.Multiplier)
	results := make([]*pb.SeatSettleResult, 0, 3)

	for i := int32(0); i < 3; i++ {
		s := t.Seats[i]
		isLandlord := i == t.LandlordSeat
		isWinner := (landlordWon && isLandlord) || (!landlordWon && !isLandlord)
		var delta int64
		if isLandlord {
			if landlordWon {
				delta = unitDelta * 2
			} else {
				delta = -unitDelta * 2
			}
		} else {
			if landlordWon {
				delta = -unitDelta
			} else {
				delta = unitDelta
			}
		}

		key := fmt.Sprintf("ddz:%d:r%d:p%d", t.ID, t.RoundNo, s.PlayerID)
		finalBeans, err := t.bridge.CommitSettlement(ctx, platform.SettlementCommit{
			IdempotencyKey: key,
			TableID:        t.ID,
			RoundNo:        t.RoundNo,
			PlayerID:       s.PlayerID,
			DeltaBeans:     delta,
			FinalBeans:     s.Beans + delta,
			Reason:         "doudizhu_round_settle",
		})
		if err == nil {
			s.Beans = finalBeans
		} else {
			s.Beans += delta
			if s.Beans < 0 {
				s.Beans = 0
			}
		}

		results = append(results, &pb.SeatSettleResult{
			SeatIndex:      i,
			PlayerId:       s.PlayerID,
			Nickname:       s.Nickname,
			IsLandlord:     isLandlord,
			IsWinner:       isWinner,
			DeltaBeans:     delta,
			FinalBeans:     s.Beans,
			RemainingCards: append([]uint32(nil), s.Hand...),
		})
	}

	t.broadcastLocked(&pb.RoundSettleNotify{
		TableId:         t.ID,
		RoundNo:         t.RoundNo,
		LandlordWon:     landlordWon,
		Spring:          spring,
		AntiSpring:      antiSpring,
		BombCount:       t.BombCount,
		RocketCount:     t.RocketCount,
		BaseScore:       t.BaseScore,
		FinalMultiplier: t.Multiplier,
		Results:         results,
	})
}

func (t *Table) freeSeatLocked() int32 {
	for i := int32(0); i < 3; i++ {
		if t.Seats[i] == nil {
			return i
		}
	}
	return -1
}

func (t *Table) findPlayerSeatLocked(playerID uint64) int32 {
	for i := int32(0); i < 3; i++ {
		if t.Seats[i] != nil && t.Seats[i].PlayerID == playerID {
			return i
		}
	}
	return -1
}

func (t *Table) allThreeReadyLocked() bool {
	for i := 0; i < 3; i++ {
		if t.Seats[i] == nil || !t.Seats[i].Ready {
			return false
		}
	}
	return true
}

func (t *Table) buildSnapshotLocked(viewerSeat int32) *pb.TableSnapshotNotify {
	seats := make([]*pb.SeatInfo, 0, 3)
	for i := int32(0); i < 3; i++ {
		s := t.Seats[i]
		if s == nil {
			continue
		}
		seats = append(seats, &pb.SeatInfo{
			SeatIndex:       i,
			PlayerId:        s.PlayerID,
			Nickname:        s.Nickname,
			CharacterId:     s.CharacterID,
			CostumeId:       s.CostumeID,
			Beans:           s.Beans,
			Ready:           s.Ready,
			Online:          s.Online,
			Trusteeship:     s.Trusteeship,
			IsLandlord:      i == t.LandlordSeat,
			HandCount:       int32(len(s.Hand)),
			BidScore:        s.BidScore,
			DoubleChoice:    s.DoubleChoice,
			DoubleActed:     s.DoubleActed,
			LastActionCards: append([]uint32(nil), s.LastActionCards...),
			LastActionPass:  s.LastActionPass,
		})
	}
	snap := &pb.TableSnapshotNotify{
		TableId:            t.ID,
		RoomCode:           t.RoomCode,
		Mode:               t.Mode,
		TierId:             t.TierID,
		RoundNo:            t.RoundNo,
		Phase:              t.Phase,
		BaseScore:          t.BaseScore,
		Multiplier:         t.Multiplier,
		LandlordSeat:       t.LandlordSeat,
		CurrentTurnSeat:    t.CurrentTurnSeat,
		LastPlaySeat:       t.LastPlaySeat,
		LastPlayType:       t.LastPlayEval.Type,
		LastPlayCards:      append([]uint32(nil), t.LastPlayCards...),
		MySeat:             viewerSeat,
		Seats:              seats,
		TurnDeadlineUnixMs: t.TurnDeadlineMs,
		ServerUnixMs:       time.Now().UnixMilli(),
	}
	if t.LandlordSeat >= 0 {
		snap.BottomCards = append([]uint32(nil), t.BottomCards...)
	}
	if viewerSeat >= 0 && viewerSeat < 3 && t.Seats[viewerSeat] != nil {
		snap.MyHand = append([]uint32(nil), t.Seats[viewerSeat].Hand...)
	}
	return snap
}

func (t *Table) broadcastLocked(msg proto.Message) {
	for _, s := range t.Seats {
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(msg)
		}
	}
}

func (t *Table) broadcastSnapshotsExceptLocked(exceptSeat int32) {
	for i := int32(0); i < 3; i++ {
		if i == exceptSeat {
			continue
		}
		s := t.Seats[i]
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(t.buildSnapshotLocked(i))
		}
	}
}
