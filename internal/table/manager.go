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
	"doudizhu_server/internal/store"
	"doudizhu_server/pb"

	"google.golang.org/protobuf/proto"
)

// ClientSink receives outgoing protobuf notifications for a connected player or spectator.
type ClientSink interface {
	Send(msg proto.Message) error
}

type TimingConfig struct {
	BidTimeout       time.Duration
	DoubleTimeout    time.Duration
	PlayTimeout      time.Duration
	TrusteeshipDelay time.Duration
	BotThinkDelay    time.Duration
}

func DefaultTimingConfig() TimingConfig {
	return TimingConfig{
		BidTimeout:       15 * time.Second,
		DoubleTimeout:    10 * time.Second,
		PlayTimeout:      25 * time.Second,
		TrusteeshipDelay: 900 * time.Millisecond,
		BotThinkDelay:    700 * time.Millisecond,
	}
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
		{TierID: 4, Name: "天劫不洗牌场", BaseScore: 300, MinBeans: 2000, Mode: "no_shuffle"},
	}
}

type PlayerStats = store.PlayerRecord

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
	IsBot           bool
	OpenHand        bool
	Hand            []uint32
	BidScore        int32
	DoubleChoice    pb.DoubleChoice
	DoubleActed     bool
	LastActionCards []uint32
	LastActionPass  bool
	PlayCount       int
	BombsInRound    int
	Sink            ClientSink
}

type Table struct {
	mu              sync.Mutex
	ID              uint64
	RoomCode        string
	Mode            pb.RoomMode
	TierID          uint32
	PuzzleID        string
	PuzzleReward    int64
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
	PlayedHistory   []uint32
	ReplayActions   []store.ReplayAction
	PassStreak      int
	BottomCards     []uint32
	BombCount       int32
	RocketCount     int32
	PotBeans        int64
	TurnStartedAt   time.Time
	TurnDeadlineMs  int64
	DeckSeed        int64
	Seats           [3]*Seat
	Spectators      map[ClientSink]uint64
	timing          TimingConfig
	bridge          platform.Bridge
	st              *store.Store
}

type Manager struct {
	mu           sync.Mutex
	nextTableID  uint64
	nextBotID    uint64
	tables       map[uint64]*Table
	byRoomCode   map[string]uint64
	playerTable  map[uint64]uint64
	tiers        map[uint32]TierConfig
	timing       TimingConfig
	bridge       platform.Bridge
	st           *store.Store
	deckSeedNext int64
}

func NewManager(bridge platform.Bridge) *Manager {
	st, _ := store.Open("", 10000)
	return NewManagerWithStore(bridge, st)
}

func NewManagerWithStore(bridge platform.Bridge, st *store.Store) *Manager {
	if st == nil {
		st, _ = store.Open("", 10000)
	}
	tiers := make(map[uint32]TierConfig)
	for _, tc := range DefaultTiers() {
		tiers[tc.TierID] = tc
	}
	return &Manager{
		nextTableID: 10001,
		nextBotID:   900001,
		tables:      make(map[uint64]*Table),
		byRoomCode:  make(map[string]uint64),
		playerTable: make(map[uint64]uint64),
		tiers:       tiers,
		timing:      DefaultTimingConfig(),
		bridge:      bridge,
		st:          st,
	}
}

func (m *Manager) Store() *store.Store { return m.st }

func (m *Manager) SetTimingConfig(cfg TimingConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.timing = cfg
	for _, tbl := range m.tables {
		tbl.mu.Lock()
		tbl.timing = cfg
		tbl.mu.Unlock()
	}
}

func (m *Manager) SetDeterministicSeed(seed int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deckSeedNext = seed
}

func (m *Manager) ListTiers() []TierConfig {
	return DefaultTiers()
}

func (m *Manager) ListPuzzles(playerID uint64) []PuzzleDef {
	prof := m.st.GetPlayer(playerID)
	cleared := make(map[string]bool, len(prof.ClearedPuzzles))
	for _, id := range prof.ClearedPuzzles {
		cleared[id] = true
	}
	list := DefaultPuzzles()
	for i := range list {
		list[i].Cleared = cleared[list[i].ID]
	}
	return list
}

func (m *Manager) GetProfile(ctx context.Context, playerID uint64) PlayerStats {
	beans, err := m.bridge.LoadBeans(ctx, playerID)
	p := m.st.GetPlayer(playerID)
	if err == nil {
		p.Beans = beans
	}
	return p
}

func (m *Manager) Leaderboard(limit int) []PlayerStats {
	return m.st.Leaderboard(limit)
}

type RoomSummary struct {
	TableID        uint64 `json:"table_id"`
	RoomCode       string `json:"room_code,omitempty"`
	Mode           string `json:"mode"`
	TierID         uint32 `json:"tier_id"`
	BaseScore      int64  `json:"base_score"`
	PlayerCount    int    `json:"player_count"`
	SpectatorCount int    `json:"spectator_count"`
	Phase          string `json:"phase"`
}

func (m *Manager) ListActiveTables() []RoomSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RoomSummary, 0, len(m.tables))
	for _, tbl := range m.tables {
		tbl.mu.Lock()
		if tbl.Mode == pb.RoomMode_ROOM_MODE_PUZZLE {
			tbl.mu.Unlock()
			continue
		}
		cnt := 0
		for _, s := range tbl.Seats {
			if s != nil {
				cnt++
			}
		}
		out = append(out, RoomSummary{
			TableID:        tbl.ID,
			RoomCode:       tbl.RoomCode,
			Mode:           tbl.Mode.String(),
			TierID:         tbl.TierID,
			BaseScore:      tbl.BaseScore,
			PlayerCount:    cnt,
			SpectatorCount: len(tbl.Spectators),
			Phase:          tbl.Phase.String(),
		})
		tbl.mu.Unlock()
	}
	return out
}

func (m *Manager) TickAll(ctx context.Context, now time.Time) {
	m.mu.Lock()
	tables := make([]*Table, 0, len(m.tables))
	for _, tbl := range m.tables {
		tables = append(tables, tbl)
	}
	m.mu.Unlock()

	for _, tbl := range tables {
		tbl.tick(ctx, now)
	}
}

func (m *Manager) MatchOrCreateClassic(playerID uint64, tierID uint32) (uint64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existingID, ok := m.playerTable[playerID]; ok {
		if tbl, exists := m.tables[existingID]; exists && tbl.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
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
		canJoin := (tbl.Mode == pb.RoomMode_ROOM_MODE_CLASSIC || tbl.Mode == pb.RoomMode_ROOM_MODE_RANKED || tbl.Mode == pb.RoomMode_ROOM_MODE_NO_SHUFFLE) &&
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
	} else if tc.Mode == "no_shuffle" {
		mode = pb.RoomMode_ROOM_MODE_NO_SHUFFLE
	}
	tbl := m.newTableLocked(mode, tc.TierID, tc.BaseScore, "")
	return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 15*time.Minute), nil
}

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

func (m *Manager) LookupFriendRoom(playerID uint64, roomCode string) (uint64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byRoomCode[roomCode]
	if !ok {
		return 0, "", errors.New("friend room not found")
	}
	return id, m.bridge.IssueTicket(playerID, id, 30*time.Minute), nil
}

func (m *Manager) IssueSpectateTicket(playerID uint64, tableID uint64) (uint64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tables[tableID]; !ok {
		return 0, "", errors.New("table not found")
	}
	return tableID, m.bridge.IssueTicket(playerID, tableID, 30*time.Minute), nil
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
		Spectators:      make(map[ClientSink]uint64),
		timing:          m.timing,
		bridge:          m.bridge,
		st:              m.st,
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

// StartPuzzle allocates a dedicated server-authoritative endgame puzzle table in PHASE_PLAYING.
func (m *Manager) StartPuzzle(ctx context.Context, req *pb.StartPuzzleReq, sink ClientSink) (*Table, int32, *pb.TableSnapshotNotify, error) {
	if req.GetPlayerId() == 0 {
		return nil, -1, nil, errors.New("player_id is required")
	}
	pdef, ok := FindPuzzleByID(req.GetPuzzleId())
	if !ok {
		return nil, -1, nil, errors.New("puzzle not found")
	}
	beans, err := m.bridge.LoadBeans(ctx, req.GetPlayerId())
	if err != nil {
		return nil, -1, nil, err
	}

	m.mu.Lock()
	tbl := m.newTableLocked(pb.RoomMode_ROOM_MODE_PUZZLE, 0, pdef.BaseScore, "")
	bot1 := m.nextBotID
	bot2 := m.nextBotID + 1
	m.nextBotID += 2
	m.mu.Unlock()

	nick := req.GetNickname()
	if nick == "" {
		nick = fmt.Sprintf("道友%d", req.GetPlayerId()%10000)
	}
	charID := req.GetCharacterId()
	if charID == "" {
		charID = "daotong"
	}
	costumeID := req.GetCostumeId()
	if costumeID == "" {
		costumeID = "daotong_base"
	}

	pHand := append([]uint32(nil), pdef.PlayerHand...)
	rHand := append([]uint32(nil), pdef.RightHand...)
	lHand := append([]uint32(nil), pdef.LeftHand...)
	rules.SortCardsDesc(pHand)
	rules.SortCardsDesc(rHand)
	rules.SortCardsDesc(lHand)

	now := time.Now()
	tbl.mu.Lock()
	tbl.PuzzleID = pdef.ID
	tbl.PuzzleReward = pdef.RewardBeans
	tbl.RoundNo = 1
	tbl.Phase = pb.TablePhase_PHASE_PLAYING
	tbl.Multiplier = 2
	tbl.LandlordSeat = 0
	tbl.CurrentTurnSeat = 0
	tbl.TurnStartedAt = now
	tbl.TurnDeadlineMs = now.Add(60 * time.Second).UnixMilli()
	tbl.Seats[0] = &Seat{
		Index: 0, PlayerID: req.GetPlayerId(), Nickname: nick, CharacterID: charID, CostumeID: costumeID,
		Beans: beans, Ready: true, Online: true, Hand: pHand, BidScore: 3, Sink: sink,
	}
	tbl.Seats[1] = &Seat{
		Index: 1, PlayerID: bot1, Nickname: "残局守擂·桃花", CharacterID: "taohua", CostumeID: "daotong_base",
		Beans: 10000, Ready: true, Online: true, IsBot: true, OpenHand: true, Hand: rHand, BidScore: 0,
	}
	tbl.Seats[2] = &Seat{
		Index: 2, PlayerID: bot2, Nickname: "残局守擂·葫芦", CharacterID: "hulu", CostumeID: "daotong_base",
		Beans: 10000, Ready: true, Online: true, IsBot: true, OpenHand: true, Hand: lHand, BidScore: 0,
	}
	snap := tbl.buildSnapshotLocked(0, false)
	tbl.mu.Unlock()
	return tbl, 0, snap, nil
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
	} else if !req.GetIsSpectator() {
		if id, ok := m.playerTable[req.GetPlayerId()]; ok {
			tbl = m.tables[id]
		} else {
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
				okJoin := (candidate.Mode == pb.RoomMode_ROOM_MODE_CLASSIC || candidate.Mode == pb.RoomMode_ROOM_MODE_RANKED) &&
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
	}
	m.mu.Unlock()

	if tbl == nil {
		return nil, -1, nil, errors.New("table not found")
	}
	if err := m.bridge.VerifyTicket(req.GetTicket(), req.GetPlayerId(), tbl.ID); err != nil {
		return nil, -1, nil, fmt.Errorf("ticket rejected: %w", err)
	}

	// Read-only spectator entry (never occupies a seat, never sees hidden hands)
	if req.GetIsSpectator() {
		tbl.mu.Lock()
		tbl.Spectators[sink] = req.GetPlayerId()
		snap := tbl.buildSnapshotLocked(-1, true)
		tbl.mu.Unlock()
		return tbl, -1, snap, nil
	}

	beans, err := m.bridge.LoadBeans(ctx, req.GetPlayerId())
	if err != nil {
		return nil, -1, nil, err
	}

	tbl.mu.Lock()
	seatIdx := tbl.findPlayerSeatLocked(req.GetPlayerId())
	if seatIdx >= 0 {
		seat := tbl.Seats[seatIdx]
		seat.Online = true
		seat.Trusteeship = false
		seat.Sink = sink
		seat.Beans = beans
		if req.GetNickname() != "" {
			seat.Nickname = req.GetNickname()
		}
		if req.GetCharacterId() != "" {
			seat.CharacterID = req.GetCharacterId()
		}
		if req.GetCostumeId() != "" {
			seat.CostumeID = req.GetCostumeId()
		}
		snap := tbl.buildSnapshotLocked(seatIdx, false)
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
		costumeID = "daotong_base"
	}

	tbl.Seats[seatIdx] = &Seat{
		Index:       seatIdx,
		PlayerID:    req.GetPlayerId(),
		Nickname:    nick,
		CharacterID: charID,
		CostumeID:   costumeID,
		Beans:       beans,
		Ready:       true,
		Online:      true,
		BidScore:    -1,
		Sink:        sink,
	}

	m.mu.Lock()
	m.playerTable[req.GetPlayerId()] = tbl.ID
	m.mu.Unlock()
	m.st.SyncPlayerIdentity(req.GetPlayerId(), nick, charID, costumeID, beans)

	snap := tbl.buildSnapshotLocked(seatIdx, false)
	tbl.broadcastSnapshotsExceptLocked(seatIdx)
	tbl.mu.Unlock()
	return tbl, seatIdx, snap, nil
}

func (m *Manager) FillBots(tbl *Table) error {
	if tbl == nil {
		return errors.New("not in a table")
	}
	botRoster := []struct {
		name    string
		charID  string
		costume string
	}{
		{"桃花道友", "taohua", "daotong_base"},
		{"葫芦真人", "hulu", "daotong_base"},
		{"青云小童", "daotong", "daotong_spring"},
	}

	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	if tbl.Phase != pb.TablePhase_PHASE_WAITING {
		return errors.New("can only fill companion seats while waiting")
	}
	usedChars := make(map[string]bool)
	for _, s := range tbl.Seats {
		if s != nil {
			usedChars[s.CharacterID] = true
		}
	}
	for i := int32(0); i < 3; i++ {
		if tbl.Seats[i] != nil {
			continue
		}
		chosen := botRoster[int(i)%len(botRoster)]
		for _, cand := range botRoster {
			if !usedChars[cand.charID] {
				chosen = cand
				usedChars[cand.charID] = true
				break
			}
		}
		m.mu.Lock()
		botID := m.nextBotID
		m.nextBotID++
		m.mu.Unlock()

		tbl.Seats[i] = &Seat{
			Index:       i,
			PlayerID:    botID,
			Nickname:    chosen.name,
			CharacterID: chosen.charID,
			CostumeID:   chosen.costume,
			Beans:       10000,
			Ready:       true,
			Online:      true,
			IsBot:       true,
			BidScore:    -1,
		}
	}
	tbl.broadcastSnapshotsExceptLocked(-1)
	if tbl.allThreeReadyLocked() {
		tbl.startRoundLocked()
	}
	return nil
}

func (m *Manager) Disconnect(tbl *Table, playerID uint64, sink ClientSink, isSpectator bool) {
	if tbl == nil {
		return
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	if isSpectator {
		delete(tbl.Spectators, sink)
		return
	}
	idx := tbl.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return
	}
	seat := tbl.Seats[idx]
	if seat.Sink != sink {
		return
	}
	seat.Online = false
	seat.Sink = nil
	if tbl.Phase == pb.TablePhase_PHASE_WAITING || tbl.Mode == pb.RoomMode_ROOM_MODE_PUZZLE {
		tbl.Seats[idx] = nil
		m.mu.Lock()
		delete(m.playerTable, playerID)
		m.mu.Unlock()
	} else {
		seat.Trusteeship = true
	}
	tbl.broadcastSnapshotsExceptLocked(-1)
}

func (m *Manager) LeaveTable(tbl *Table, playerID uint64, sink ClientSink, isSpectator bool) error {
	if tbl == nil {
		return errors.New("not in a table")
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	if isSpectator {
		delete(tbl.Spectators, sink)
		return nil
	}
	idx := tbl.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return nil
	}
	if tbl.Mode != pb.RoomMode_ROOM_MODE_PUZZLE && tbl.Phase != pb.TablePhase_PHASE_WAITING && tbl.Phase != pb.TablePhase_PHASE_SETTLED {
		return errors.New("cannot leave mid-round; disconnect will preserve seat for reconnect")
	}
	tbl.Seats[idx] = nil
	m.mu.Lock()
	delete(m.playerTable, playerID)
	m.mu.Unlock()
	tbl.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) TryStartIfReady() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Phase == pb.TablePhase_PHASE_WAITING && t.allThreeReadyLocked() {
		t.startRoundLocked()
	}
}

func (t *Table) SetReady(playerID uint64, ready bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE {
		return errors.New("select a puzzle from lobby to retry")
	}
	if t.Phase != pb.TablePhase_PHASE_WAITING && t.Phase != pb.TablePhase_PHASE_SETTLED {
		return errors.New("round already running")
	}
	if t.Phase == pb.TablePhase_PHASE_SETTLED {
		t.Phase = pb.TablePhase_PHASE_WAITING
		for _, s := range t.Seats {
			if s != nil && s.IsBot {
				s.Ready = true
			}
		}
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

func (t *Table) HandleOpenHand(playerID uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	seat := t.Seats[idx]
	if seat.OpenHand {
		return errors.New("already revealed open hand")
	}
	if t.Phase != pb.TablePhase_PHASE_BIDDING && t.Phase != pb.TablePhase_PHASE_DOUBLING &&
		!(t.Phase == pb.TablePhase_PHASE_PLAYING && seat.PlayCount == 0) {
		return errors.New("open hand (明牌) is only allowed before your first play")
	}
	seat.OpenHand = true
	t.Multiplier *= 2
	if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
		t.PotBeans += t.BaseScore
	}
	t.broadcastLocked(&pb.OpenHandNotify{
		TableId:    t.ID,
		SeatIndex:  idx,
		Cards:      append([]uint32(nil), seat.Hand...),
		Multiplier: t.Multiplier,
		PotBeans:   t.PotBeans,
	})
	t.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) UpdateCosmetic(playerID uint64, charID, costumeID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	if charID != "" {
		t.Seats[idx].CharacterID = charID
	}
	if costumeID != "" {
		t.Seats[idx].CostumeID = costumeID
	}
	t.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) HandleChat(playerID uint64, req *pb.ChatReq) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	seat := t.Seats[idx]
	t.broadcastLocked(&pb.ChatNotify{
		TableId:      t.ID,
		SeatIndex:    idx,
		PlayerId:     seat.PlayerID,
		Nickname:     seat.Nickname,
		PresetId:     req.GetPresetId(),
		Expression:   req.GetExpression(),
		Text:         req.GetText(),
		ServerUnixMs: time.Now().UnixMilli(),
	})
	return nil
}

func (t *Table) tick(ctx context.Context, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	nowMs := now.UnixMilli()
	elapsed := now.Sub(t.TurnStartedAt)

	switch t.Phase {
	case pb.TablePhase_PHASE_BIDDING:
		idx := t.CurrentTurnSeat
		if idx < 0 || idx >= 3 || t.Seats[idx] == nil {
			return
		}
		seat := t.Seats[idx]
		shouldAuto := (seat.IsBot && elapsed >= t.timing.BotThinkDelay) ||
			(seat.Trusteeship && elapsed >= t.timing.TrusteeshipDelay) ||
			nowMs >= t.TurnDeadlineMs
		if shouldAuto {
			score := int32(0)
			if seat.IsBot && t.HighestBid < 3 {
				score = t.decideBotBidLocked(seat)
			}
			_ = t.handleBidLocked(idx, score)
		}

	case pb.TablePhase_PHASE_DOUBLING:
		for i := int32(0); i < 3; i++ {
			seat := t.Seats[i]
			if seat == nil || seat.DoubleActed {
				continue
			}
			shouldAuto := (seat.IsBot && elapsed >= t.timing.BotThinkDelay) ||
				(seat.Trusteeship && elapsed >= t.timing.TrusteeshipDelay) ||
				nowMs >= t.TurnDeadlineMs
			if shouldAuto {
				_ = t.handleDoubleLocked(i, pb.DoubleChoice_DOUBLE_NONE)
			}
		}

	case pb.TablePhase_PHASE_PLAYING:
		idx := t.CurrentTurnSeat
		if idx < 0 || idx >= 3 || t.Seats[idx] == nil {
			return
		}
		seat := t.Seats[idx]
		shouldAuto := false
		if seat.IsBot && elapsed >= t.timing.BotThinkDelay {
			shouldAuto = true
		} else if seat.Trusteeship && elapsed >= t.timing.TrusteeshipDelay {
			shouldAuto = true
		} else if !seat.IsBot && t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE && nowMs >= t.TurnDeadlineMs {
			seat.Trusteeship = true
			shouldAuto = true
		}
		if shouldAuto {
			prev := t.LastPlayEval
			if t.LastPlaySeat == -1 || t.LastPlaySeat == idx {
				prev = rules.Evaluation{}
			}
			cards, pass := rules.FindAutoPlay(seat.Hand, prev)
			_, _ = t.handlePlayLocked(ctx, idx, &pb.PlayCardsReq{Pass: pass, Cards: cards})
		}
	}
}

func (t *Table) decideBotBidLocked(seat *Seat) int32 {
	highCards := 0
	for _, c := range seat.Hand {
		if rules.Rank(c) >= 12 {
			highCards++
		}
	}
	want := int32(0)
	if highCards >= 4 {
		want = 3
	} else if highCards >= 3 {
		want = 2
	} else if highCards >= 2 {
		want = 1
	}
	if want > t.HighestBid {
		return want
	}
	return 0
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
	return t.handleBidLocked(idx, score)
}

func (t *Table) handleBidLocked(idx int32, score int32) error {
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

	now := time.Now()
	t.TurnStartedAt = now
	landlordConfirmed := false
	if score == 3 || t.BidTurnsTaken >= 3 {
		if t.HighestBidSeat < 0 {
			t.HighestBid = 1
			t.HighestBidSeat = t.FirstBidSeat
		}
		landlordConfirmed = true
		t.LandlordSeat = t.HighestBidSeat
		// Preserve any open-hand multiplier already applied during bidding
		if t.Multiplier < 1 {
			t.Multiplier = 1
		}
		t.Multiplier *= t.HighestBid
		ll := t.Seats[t.LandlordSeat]
		ll.Hand = append(ll.Hand, t.BottomCards...)
		rules.SortCardsDesc(ll.Hand)
		t.Phase = pb.TablePhase_PHASE_DOUBLING
		t.CurrentTurnSeat = -1
		t.TurnDeadlineMs = now.Add(t.timing.DoubleTimeout).UnixMilli()
	} else {
		t.CurrentTurnSeat = (t.CurrentTurnSeat + 1) % 3
		t.TurnDeadlineMs = now.Add(t.timing.BidTimeout).UnixMilli()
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
	return t.handleDoubleLocked(idx, choice)
}

func (t *Table) handleDoubleLocked(idx int32, choice pb.DoubleChoice) error {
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
		now := time.Now()
		t.Phase = pb.TablePhase_PHASE_PLAYING
		t.CurrentTurnSeat = t.LandlordSeat
		t.LastPlaySeat = -1
		t.LastPlayEval = rules.Evaluation{}
		t.LastPlayCards = nil
		t.PassStreak = 0
		t.TurnStartedAt = now
		t.TurnDeadlineMs = now.Add(t.timing.PlayTimeout).UnixMilli()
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
	return t.handlePlayLocked(ctx, idx, req)
}

func (t *Table) handlePlayLocked(ctx context.Context, idx int32, req *pb.PlayCardsReq) (*pb.PlayCardsResp, error) {
	seat := t.Seats[idx]
	isFreeLead := t.LastPlaySeat == -1 || t.LastPlaySeat == idx
	now := time.Now()

	if req.GetPass() {
		if isFreeLead {
			return &pb.PlayCardsResp{Ok: false, ErrMsg: "cannot pass when leading a trick"}, nil
		}
		seat.LastActionPass = true
		seat.LastActionCards = nil
		t.PassStreak++
		t.ReplayActions = append(t.ReplayActions, store.ReplayAction{
			SeatIndex: idx, Pass: true, HandType: pb.HandType_HAND_PASS.String(),
		})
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
		t.TurnStartedAt = now
		t.TurnDeadlineMs = now.Add(t.timing.PlayTimeout).UnixMilli()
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
			PotBeans:           t.PotBeans,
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
	t.PlayedHistory = append(t.PlayedHistory, cards...)
	t.ReplayActions = append(t.ReplayActions, store.ReplayAction{
		SeatIndex: idx, Pass: false, HandType: eval.Type.String(), Cards: cards,
	})
	t.PassStreak = 0

	if eval.Type == pb.HandType_HAND_BOMB {
		t.BombCount++
		seat.BombsInRound++
		t.Multiplier *= 2
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 2
		}
	} else if eval.Type == pb.HandType_HAND_ROCKET {
		t.RocketCount++
		seat.BombsInRound++
		t.Multiplier *= 2
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 4
		}
	}

	roundEnded := len(seat.Hand) == 0
	nextSeat := (idx + 1) % 3
	if roundEnded {
		nextSeat = -1
	}
	t.CurrentTurnSeat = nextSeat
	t.TurnStartedAt = now
	t.TurnDeadlineMs = now.Add(t.timing.PlayTimeout).UnixMilli()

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
		PotBeans:           t.PotBeans,
	})

	if roundEnded {
		t.settleRoundLocked(ctx, idx)
	}
	return &pb.PlayCardsResp{Ok: true, HandType: eval.Type}, nil
}

func (t *Table) startRoundLocked() {
	now := time.Now()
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
	t.PlayedHistory = nil
	t.ReplayActions = nil
	t.PassStreak = 0
	t.BombCount = 0
	t.RocketCount = 0
	t.PotBeans = 0

	var deck []uint32
	if t.Mode == pb.RoomMode_ROOM_MODE_NO_SHUFFLE {
		deck = rules.NewNoShuffleDeck(t.DeckSeed)
	} else {
		deck = rules.NewShuffledDeck(t.DeckSeed)
	}
	if t.DeckSeed != 0 {
		t.DeckSeed++
	}
	t.FirstBidSeat = int32((t.RoundNo - 1) % 3)
	t.CurrentTurnSeat = t.FirstBidSeat
	t.TurnStartedAt = now
	t.TurnDeadlineMs = now.Add(t.timing.BidTimeout).UnixMilli()

	for i := 0; i < 3; i++ {
		hand := append([]uint32(nil), deck[i*17:(i+1)*17]...)
		rules.SortCardsDesc(hand)
		s := t.Seats[i]
		s.Hand = hand
		s.BidScore = -1
		s.DoubleChoice = pb.DoubleChoice_DOUBLE_NONE
		s.DoubleActed = false
		s.OpenHand = false
		s.LastActionCards = nil
		s.LastActionPass = false
		s.PlayCount = 0
		s.BombsInRound = 0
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
	for sp := range t.Spectators {
		_ = sp.Send(t.buildSnapshotLocked(-1, true))
	}
}

func (t *Table) settleRoundLocked(ctx context.Context, winnerSeat int32) {
	t.Phase = pb.TablePhase_PHASE_SETTLED
	t.CurrentTurnSeat = -1

	landlordWon := winnerSeat == t.LandlordSeat
	spring := false
	antiSpring := false
	if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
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
			t.PotBeans += t.BaseScore * 3
		}
	}

	var puzzleBonus int64
	if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE && landlordWon && t.Seats[0] != nil {
		puzzleBonus, _ = t.st.MarkPuzzleCleared(t.Seats[0].PlayerID, t.PuzzleID, t.PuzzleReward)
	}

	unitDelta := t.BaseScore * int64(t.Multiplier)
	results := make([]*pb.SeatSettleResult, 0, 3)
	replaySeats := make([]store.ReplaySeatSummary, 0, 3)

	for i := int32(0); i < 3; i++ {
		s := t.Seats[i]
		isLandlord := i == t.LandlordSeat
		isWinner := (landlordWon && isLandlord) || (!landlordWon && !isLandlord)
		var delta int64
		var potBonus int64
		if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE {
			if i == 0 && landlordWon {
				delta = puzzleBonus
			}
		} else if isLandlord {
			if landlordWon {
				delta = unitDelta * 2
				potBonus = t.PotBeans
			} else {
				delta = -unitDelta * 2
			}
		} else {
			if landlordWon {
				delta = -unitDelta
			} else {
				delta = unitDelta
				potBonus = t.PotBeans / 2
			}
		}
		totalDelta := delta + potBonus

		var rankUp bool
		var newRankTitle string
		var rankPoints int
		var winStreak int
		if !s.IsBot && t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			key := fmt.Sprintf("ddz:%d:r%d:p%d", t.ID, t.RoundNo, s.PlayerID)
			finalBeans, err := t.bridge.CommitSettlement(ctx, platform.SettlementCommit{
				IdempotencyKey: key,
				TableID:        t.ID,
				RoundNo:        t.RoundNo,
				PlayerID:       s.PlayerID,
				DeltaBeans:     totalDelta,
				FinalBeans:     s.Beans + totalDelta,
				Reason:         "doudizhu_round_settle",
			})
			if err == nil {
				s.Beans = finalBeans
			} else {
				s.Beans += totalDelta
				if s.Beans < 0 {
					s.Beans = 0
				}
			}
			rankUp, newRankTitle, rankPoints, winStreak = t.st.RecordRoundOutcome(s.PlayerID, s.Nickname, isWinner, s.BombsInRound, s.Beans)
		} else if !s.IsBot && t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE {
			p := t.st.GetPlayer(s.PlayerID)
			s.Beans = p.Beans
			newRankTitle = p.RankTitle
			rankPoints = p.RankPoints
			winStreak = p.WinStreak
		} else {
			s.Beans += totalDelta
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
			RankUp:         rankUp,
			NewRankTitle:   newRankTitle,
			RankPoints:     int32(rankPoints),
			WinStreak:      int32(winStreak),
			PotBonusBeans:  potBonus,
		})
		replaySeats = append(replaySeats, store.ReplaySeatSummary{
			SeatIndex: i, PlayerID: s.PlayerID, Nickname: s.Nickname,
			IsLandlord: isLandlord, IsWinner: isWinner, DeltaBeans: totalDelta, FinalBeans: s.Beans,
		})
	}

	t.st.AppendReplay(store.ReplayRecord{
		ID:              fmt.Sprintf("%d-r%d-%d", t.ID, t.RoundNo, time.Now().UnixMilli()),
		TableID:         t.ID,
		RoundNo:         t.RoundNo,
		Mode:            t.Mode.String(),
		FinishedAtMs:    time.Now().UnixMilli(),
		LandlordWon:     landlordWon,
		Spring:          spring,
		AntiSpring:      antiSpring,
		BombCount:       t.BombCount,
		RocketCount:     t.RocketCount,
		BaseScore:       t.BaseScore,
		FinalMultiplier: t.Multiplier,
		Seats:           replaySeats,
		Actions:         append([]store.ReplayAction(nil), t.ReplayActions...),
	})

	t.broadcastLocked(&pb.RoundSettleNotify{
		TableId:          t.ID,
		RoundNo:          t.RoundNo,
		LandlordWon:      landlordWon,
		Spring:           spring,
		AntiSpring:       antiSpring,
		BombCount:        t.BombCount,
		RocketCount:      t.RocketCount,
		BaseScore:        t.BaseScore,
		FinalMultiplier:  t.Multiplier,
		Results:          results,
		PuzzleId:         t.PuzzleID,
		PuzzleBonusBeans: puzzleBonus,
		PotBeans:         t.PotBeans,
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

func (t *Table) seatRankTitleLocked(s *Seat) string {
	if s == nil || s.IsBot || t.st == nil {
		return "炼气境"
	}
	return t.st.GetPlayer(s.PlayerID).RankTitle
}

func (t *Table) seatWinStreakLocked(s *Seat) int32 {
	if s == nil || s.IsBot || t.st == nil {
		return 0
	}
	return int32(t.st.GetPlayer(s.PlayerID).WinStreak)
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

func (t *Table) buildSnapshotLocked(viewerSeat int32, isSpectator bool) *pb.TableSnapshotNotify {
	seats := make([]*pb.SeatInfo, 0, 3)
	for i := int32(0); i < 3; i++ {
		s := t.Seats[i]
		if s == nil {
			continue
		}
		info := &pb.SeatInfo{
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
			IsBot:           s.IsBot,
			OpenHand:        s.OpenHand,
			RankTitle:       t.seatRankTitleLocked(s),
			WinStreak:       t.seatWinStreakLocked(s),
		}
		if s.OpenHand {
			info.OpenHandCards = append([]uint32(nil), s.Hand...)
		}
		seats = append(seats, info)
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
		PlayedCardsHistory: append([]uint32(nil), t.PlayedHistory...),
		IsSpectator:        isSpectator,
		PuzzleId:           t.PuzzleID,
		SpectatorCount:     int32(len(t.Spectators)),
		PotBeans:           t.PotBeans,
	}
	if t.LandlordSeat >= 0 && len(t.BottomCards) > 0 {
		snap.BottomCards = append([]uint32(nil), t.BottomCards...)
	}
	if !isSpectator && viewerSeat >= 0 && viewerSeat < 3 && t.Seats[viewerSeat] != nil {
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
	for sp := range t.Spectators {
		_ = sp.Send(msg)
	}
}

func (t *Table) broadcastSnapshotsExceptLocked(exceptSeat int32) {
	for i := int32(0); i < 3; i++ {
		if i == exceptSeat {
			continue
		}
		s := t.Seats[i]
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(t.buildSnapshotLocked(i, false))
		}
	}
	for sp := range t.Spectators {
		_ = sp.Send(t.buildSnapshotLocked(-1, true))
	}
}
