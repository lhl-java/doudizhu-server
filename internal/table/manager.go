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
	TierID        uint32 `json:"tier_id"`
	Name          string `json:"name"`
	BaseScore     int64  `json:"base_score"`
	MinBeans      int64  `json:"min_beans"`
	Mode          string `json:"mode"`
	MaxMultiplier int32  `json:"max_multiplier"`
}

func DefaultTiers() []TierConfig {
	return []TierConfig{
		{TierID: 1, Name: "青云新手场", BaseScore: 100, MinBeans: 1000, Mode: "classic", MaxMultiplier: 64},
		{TierID: 2, Name: "玉清进阶场", BaseScore: 500, MinBeans: 5000, Mode: "classic", MaxMultiplier: 256},
		{TierID: 3, Name: "紫霄排位场", BaseScore: 2000, MinBeans: 20000, Mode: "ranked", MaxMultiplier: 512},
		{TierID: 4, Name: "天劫不洗牌", BaseScore: 300, MinBeans: 2000, Mode: "no_shuffle", MaxMultiplier: 2048},
		{TierID: 5, Name: "仙符单癞子", BaseScore: 400, MinBeans: 2000, Mode: "laizi", MaxMultiplier: 1024},
		{TierID: 6, Name: "天地双癞子", BaseScore: 600, MinBeans: 3000, Mode: "tiandi_laizi", MaxMultiplier: 2048},
		{TierID: 7, Name: "欢乐抢地主", BaseScore: 200, MinBeans: 1500, Mode: "grab_landlord", MaxMultiplier: 512},
		{TierID: 8, Name: "二人极速让牌", BaseScore: 300, MinBeans: 1500, Mode: "two_player", MaxMultiplier: 512},
		{TierID: 9, Name: "疯狂换三张", BaseScore: 400, MinBeans: 2000, Mode: "swap_three", MaxMultiplier: 512},
		{TierID: 10, Name: "2v2组队开黑", BaseScore: 300, MinBeans: 1500, Mode: "team_2v2", MaxMultiplier: 512},
		{TierID: 11, Name: "四人两副牌", BaseScore: 500, MinBeans: 3000, Mode: "four_player", MaxMultiplier: 2048},
	}
}

func ParseRoomMode(name string) pb.RoomMode {
	switch name {
	case "ranked":
		return pb.RoomMode_ROOM_MODE_RANKED
	case "no_shuffle":
		return pb.RoomMode_ROOM_MODE_NO_SHUFFLE
	case "laizi":
		return pb.RoomMode_ROOM_MODE_LAIZI
	case "tiandi_laizi":
		return pb.RoomMode_ROOM_MODE_TIANDI_LAIZI
	case "grab_landlord":
		return pb.RoomMode_ROOM_MODE_GRAB_LANDLORD
	case "two_player":
		return pb.RoomMode_ROOM_MODE_TWO_PLAYER
	case "swap_three":
		return pb.RoomMode_ROOM_MODE_SWAP_THREE
	case "tournament":
		return pb.RoomMode_ROOM_MODE_TOURNAMENT
	case "team_2v2":
		return pb.RoomMode_ROOM_MODE_TEAM_2V2
	case "four_player":
		return pb.RoomMode_ROOM_MODE_FOUR_PLAYER
	case "friend":
		return pb.RoomMode_ROOM_MODE_FRIEND
	default:
		return pb.RoomMode_ROOM_MODE_CLASSIC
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
	OpenHandMult    int32
	PreOpenHand     bool
	Hand            []uint32
	BidScore        int32
	DoubleChoice    pb.DoubleChoice
	DoubleActed     bool
	LastActionCards []uint32
	LastActionPass  bool
	PlayCount       int
	BombsInRound    int
	SwapSubmitted   bool
	SwapCards       []uint32
	Sink            ClientSink
}

type puzzleSnapshot struct {
	Hands         [3][]uint32
	LastPlaySeat  int32
	LastPlayEval  rules.Evaluation
	LastPlayCards []uint32
	PassStreak    int
	PlayedHistory []uint32
	Multiplier    int32
	BombCount     int32
	RocketCount   int32
}

type Table struct {
	mu                    sync.Mutex
	ID                    uint64
	RoomCode              string
	Mode                  pb.RoomMode
	TierID                uint32
	PuzzleID              string
	PuzzleReward          int64
	puzzleUndoHistory     []puzzleSnapshot
	TournamentID          string
	TournamentPrize       int64
	TournamentStage       int32
	TournamentTotalStages int32
	TournamentStageName   string
	TournamentStageMult   int32
	JJCupID               string
	JJCupStageLabel       string
	JJCupCutLine          int32
	JJCupScore            int32
	FixedFirstBidSeat     int32
	RoundNo               uint32
	Phase                 pb.TablePhase
	BaseScore             int64
	Multiplier            int32
	MaxMultiplier         int32
	MultiplierCapped      bool
	HighestBid      int32
	HighestBidSeat  int32
	BidTurnsTaken   int
	GrabCallerSeat  int32
	GrabCount       int32
	GrabReclaimed   bool
	LetCards        int32
	TianLaiziRank   int32
	DiLaiziRank     int32
	FirstBidSeat    int32
	LandlordSeat    int32
	CurrentTurnSeat int32
	LastPlaySeat    int32
	LastPlayEval    rules.Evaluation
	LastPlayCards   []uint32
	PlayedHistory   []uint32
	ReplayActions   []store.ReplayAction
	PassStreak        int
	BottomCards       []uint32
	BottomBonusMult   int32
	BottomBonusLabel  string
	BombCount         int32
	RocketCount       int32
	PotBeans          int64
	TurnStartedAt     time.Time
	TurnDeadlineMs    int64
	DeckSeed          int64
	Seats             [4]*Seat
	Spectators        map[ClientSink]uint64
	timing            TimingConfig
	bridge            platform.Bridge
	st                *store.Store
	onTourneyStageEnd func(ctx context.Context, tableID uint64, roundNo uint32, tournamentID string, stage int32, playerID uint64, nickname string, isWinner bool, isBot bool) TourneyStageOutcome
	onJJCupRoundEnd   func(ctx context.Context, tableID uint64, roundNo uint32, cupID string, playerID uint64, nickname string, deltaPoints int64) JJCupRoundOutcome
}

type Manager struct {
	mu            sync.Mutex
	nextTableID   uint64
	nextBotID     uint64
	tables        map[uint64]*Table
	byRoomCode    map[string]uint64
	playerTable   map[uint64]uint64
	tiers         map[uint32]TierConfig
	timing        TimingConfig
	bridge        platform.Bridge
	st            *store.Store
	deckSeedNext  int64
	tourneyChamps []TournamentChampion
	tourneyRuns   map[uint64]*TournamentRun
	jjChamps      []JJCupChampion
	jjRuns        map[uint64]*JJCupRun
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
		tourneyRuns: make(map[uint64]*TournamentRun),
		jjRuns:      make(map[uint64]*JJCupRun),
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
		canJoin := tbl.Mode != pb.RoomMode_ROOM_MODE_FRIEND &&
			tbl.Mode != pb.RoomMode_ROOM_MODE_PUZZLE &&
			tbl.TournamentID == "" &&
			tbl.TierID == tc.TierID &&
			tbl.Phase == pb.TablePhase_PHASE_WAITING &&
			tbl.freeSeatLocked() >= 0
		tbl.mu.Unlock()
		if canJoin {
			return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 15*time.Minute), nil
		}
	}

	mode := ParseRoomMode(tc.Mode)
	tbl := m.newTableLocked(mode, tc.TierID, tc.BaseScore, "")
	return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 15*time.Minute), nil
}

func (m *Manager) CreateFriendRoom(playerID uint64, baseScore int64) (uint64, string, string, error) {
	return m.CreateFriendRoomWithMode(playerID, baseScore, "friend")
}

func (m *Manager) CreateFriendRoomWithMode(playerID uint64, baseScore int64, modeName string) (uint64, string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if baseScore <= 0 {
		baseScore = 100
	}
	mode := ParseRoomMode(modeName)
	if mode == pb.RoomMode_ROOM_MODE_CLASSIC || mode == pb.RoomMode_ROOM_MODE_RANKED || mode == pb.RoomMode_ROOM_MODE_PUZZLE || mode == pb.RoomMode_ROOM_MODE_TOURNAMENT {
		mode = pb.RoomMode_ROOM_MODE_FRIEND
	}
	code := m.allocateRoomCodeLocked()
	tbl := m.newTableLocked(mode, 0, baseScore, code)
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
	maxMult := int32(512)
	if tc, ok := m.tiers[tierID]; ok && tc.MaxMultiplier > 0 {
		maxMult = tc.MaxMultiplier
	} else if mode == pb.RoomMode_ROOM_MODE_NO_SHUFFLE || mode == pb.RoomMode_ROOM_MODE_TIANDI_LAIZI || mode == pb.RoomMode_ROOM_MODE_FOUR_PLAYER {
		maxMult = 2048
	} else if mode == pb.RoomMode_ROOM_MODE_PUZZLE {
		maxMult = 0
	}
	tbl := &Table{
		ID:                id,
		RoomCode:          roomCode,
		Mode:              mode,
		TierID:            tierID,
		Phase:             pb.TablePhase_PHASE_WAITING,
		BaseScore:         baseScore,
		Multiplier:        1,
		MaxMultiplier:     maxMult,
		FixedFirstBidSeat: -1,
		LandlordSeat:      -1,
		CurrentTurnSeat:   -1,
		LastPlaySeat:      -1,
		HighestBidSeat:    -1,
		GrabCallerSeat:    -1,
		TianLaiziRank:     -1,
		DiLaiziRank:       -1,
		DeckSeed:          seed,
		Spectators:        make(map[ClientSink]uint64),
		timing:            m.timing,
		bridge:            m.bridge,
		st:                m.st,
		onTourneyStageEnd: m.handleTournamentStageEnd,
		onJJCupRoundEnd:   m.handleJJCupRoundEnd,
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
				okJoin := candidate.Mode != pb.RoomMode_ROOM_MODE_FRIEND &&
					candidate.Mode != pb.RoomMode_ROOM_MODE_PUZZLE &&
					candidate.TournamentID == "" &&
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
				tbl = m.newTableLocked(ParseRoomMode(tc.Mode), tc.TierID, tc.BaseScore, "")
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
		capSeats := tbl.seatCap()
		tbl.mu.Unlock()
		return nil, -1, nil, fmt.Errorf("table is full (%d/%d)", capSeats, capSeats)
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
		{"玄玉仙师", "daotong", "daotong_moon"},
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
	for i := int32(0); i < tbl.seatCap(); i++ {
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

func (t *Table) applyMultiplierCapLocked() {
	if t.MaxMultiplier > 0 && t.Multiplier > t.MaxMultiplier {
		t.Multiplier = t.MaxMultiplier
		t.MultiplierCapped = true
	}
}

func (t *Table) HandleOpenHand(playerID uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	seat := t.Seats[idx]
	if t.Phase == pb.TablePhase_PHASE_WAITING {
		// Pre-deal "明牌开始 ×5": arm open-hand before cards are dealt!
		if seat.PreOpenHand {
			return errors.New("already armed pre-deal open hand (明牌开始 ×5)")
		}
		seat.PreOpenHand = true
		t.broadcastSnapshotsExceptLocked(-1)
		return nil
	}
	if seat.OpenHand {
		return errors.New("already revealed open hand")
	}
	var openMult int32
	switch t.Phase {
	case pb.TablePhase_PHASE_BIDDING:
		openMult = 3 // 发牌/叫地主阶段：明牌抢攻 ×3
	case pb.TablePhase_PHASE_DOUBLING, pb.TablePhase_PHASE_REDOUBLING:
		openMult = 2 // 加倍/反加倍阶段：常规明牌 ×2
	case pb.TablePhase_PHASE_PLAYING:
		if seat.PlayCount != 0 {
			return errors.New("open hand (明牌) is only allowed before your first play")
		}
		openMult = 2
	default:
		return errors.New("open hand (明牌) is only allowed before your first play")
	}
	seat.OpenHand = true
	seat.OpenHandMult = openMult
	t.Multiplier *= openMult
	t.applyMultiplierCapLocked()
	if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
		t.PotBeans += t.BaseScore * int64(openMult-1)
	}
	t.broadcastLocked(&pb.OpenHandNotify{
		TableId:      t.ID,
		SeatIndex:    idx,
		Cards:        append([]uint32(nil), seat.Hand...),
		Multiplier:   t.Multiplier,
		PotBeans:     t.PotBeans,
		OpenHandMult: openMult,
	})
	t.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) HandleUndoPuzzleMove(playerID uint64) (*pb.UndoPuzzleMoveResp, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
		return &pb.UndoPuzzleMoveResp{Ok: false, ErrMsg: "悔牌仅限道门残局模式使用"}, nil
	}
	idx := t.findPlayerSeatLocked(playerID)
	if idx != 0 {
		return &pb.UndoPuzzleMoveResp{Ok: false, ErrMsg: "seat not found"}, nil
	}
	if len(t.puzzleUndoHistory) == 0 {
		return &pb.UndoPuzzleMoveResp{Ok: false, ErrMsg: "当前没有可悔牌的历史步骤"}, nil
	}
	snap := t.puzzleUndoHistory[len(t.puzzleUndoHistory)-1]
	t.puzzleUndoHistory = t.puzzleUndoHistory[:len(t.puzzleUndoHistory)-1]

	t.Phase = pb.TablePhase_PHASE_PLAYING
	t.CurrentTurnSeat = 0
	t.LastPlaySeat = snap.LastPlaySeat
	t.LastPlayEval = snap.LastPlayEval
	t.LastPlayCards = append([]uint32(nil), snap.LastPlayCards...)
	t.PassStreak = snap.PassStreak
	t.PlayedHistory = append([]uint32(nil), snap.PlayedHistory...)
	t.Multiplier = snap.Multiplier
	t.BombCount = snap.BombCount
	t.RocketCount = snap.RocketCount
	now := time.Now()
	t.TurnStartedAt = now
	t.TurnDeadlineMs = now.Add(t.timing.PlayTimeout).UnixMilli()
	for i := 0; i < 3; i++ {
		if t.Seats[i] != nil {
			t.Seats[i].Hand = append([]uint32(nil), snap.Hands[i]...)
			t.Seats[i].LastActionCards = nil
			t.Seats[i].LastActionPass = false
		}
	}
	t.broadcastSnapshotsExceptLocked(-1)
	return &pb.UndoPuzzleMoveResp{Ok: true, RemainingHistory: int32(len(t.puzzleUndoHistory))}, nil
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
		TargetSeat:   req.GetTargetSeat(),
		EmoteId:      req.GetEmoteId(),
	})
	return nil
}

func (t *Table) seatCap() int32 {
	switch t.Mode {
	case pb.RoomMode_ROOM_MODE_TWO_PLAYER:
		return 2
	case pb.RoomMode_ROOM_MODE_TEAM_2V2, pb.RoomMode_ROOM_MODE_FOUR_PLAYER:
		return 4
	default:
		return 3
	}
}

func (t *Table) isTeam2v2() bool {
	return t.Mode == pb.RoomMode_ROOM_MODE_TEAM_2V2
}

func (t *Table) isTwoDeck() bool {
	return t.Mode == pb.RoomMode_ROOM_MODE_FOUR_PLAYER
}

func (t *Table) seatTeam(idx int32) int32 {
	if !t.isTeam2v2() {
		return -1
	}
	return idx % 2
}

func (t *Table) activeSeatsCountLocked() int {
	capSeats := t.seatCap()
	cnt := 0
	for i := int32(0); i < capSeats; i++ {
		if t.Seats[i] != nil && len(t.Seats[i].Hand) > 0 {
			cnt++
		}
	}
	return cnt
}

func (t *Table) nextActiveSeatLocked(from int32) int32 {
	capSeats := t.seatCap()
	for step := int32(1); step <= capSeats; step++ {
		cand := (from + step) % capSeats
		if t.Seats[cand] != nil && len(t.Seats[cand].Hand) > 0 {
			return cand
		}
	}
	return -1
}

func (t *Table) isGrabMode() bool {
	return t.Mode == pb.RoomMode_ROOM_MODE_GRAB_LANDLORD || t.Mode == pb.RoomMode_ROOM_MODE_TWO_PLAYER
}

func (t *Table) activeLaiziRanks() []int {
	if t.Mode != pb.RoomMode_ROOM_MODE_LAIZI && t.Mode != pb.RoomMode_ROOM_MODE_TIANDI_LAIZI {
		return nil
	}
	var ranks []int
	if t.TianLaiziRank >= 0 && t.TianLaiziRank <= 12 {
		ranks = append(ranks, int(t.TianLaiziRank))
	}
	if t.DiLaiziRank >= 0 && t.DiLaiziRank <= 12 && t.DiLaiziRank != t.TianLaiziRank {
		ranks = append(ranks, int(t.DiLaiziRank))
	}
	return ranks
}

func (t *Table) HandleSwapThree(playerID uint64, cards []uint32) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Phase != pb.TablePhase_PHASE_SWAP_THREE {
		return errors.New("table is not in swap-three phase")
	}
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	return t.handleSwapThreeLocked(idx, cards)
}

func (t *Table) handleSwapThreeLocked(idx int32, cards []uint32) error {
	seat := t.Seats[idx]
	if seat == nil {
		return errors.New("seat not found")
	}
	if seat.SwapSubmitted {
		return errors.New("already submitted swap-three cards")
	}
	if len(cards) != 3 {
		return errors.New("must select exactly 3 cards to swap")
	}
	seen := make(map[uint32]struct{}, 3)
	for _, c := range cards {
		if _, dup := seen[c]; dup {
			return errors.New("duplicate cards in swap selection")
		}
		seen[c] = struct{}{}
	}
	if !rules.ContainsAll(seat.Hand, cards) {
		return errors.New("selected swap cards are not in hand")
	}

	seat.SwapSubmitted = true
	seat.SwapCards = append([]uint32(nil), cards...)

	allDone := true
	capSeats := t.seatCap()
	for i := int32(0); i < capSeats; i++ {
		if t.Seats[i] == nil || !t.Seats[i].SwapSubmitted {
			allDone = false
			break
		}
	}

	if !allDone {
		t.broadcastLocked(&pb.SwapThreeNotify{
			TableId:            t.ID,
			SeatIndex:          idx,
			AllDone:            false,
			Phase:              t.Phase,
			NextTurnSeat:       -1,
			TurnDeadlineUnixMs: t.TurnDeadlineMs,
		})
		t.broadcastSnapshotsExceptLocked(-1)
		return nil
	}

	// Clockwise 3-card exchange: Seat i gives SwapCards to Seat (i+1)%capSeats.
	given := make([][]uint32, capSeats)
	for i := int32(0); i < capSeats; i++ {
		given[i] = append([]uint32(nil), t.Seats[i].SwapCards...)
	}
	received := make([][]uint32, capSeats)
	for i := int32(0); i < capSeats; i++ {
		fromSeat := (i + capSeats - 1) % capSeats
		received[i] = append([]uint32(nil), given[fromSeat]...)
		s := t.Seats[i]
		s.Hand = rules.RemoveCards(s.Hand, given[i])
		s.Hand = append(s.Hand, received[i]...)
		rules.SortCardsDesc(s.Hand)
	}

	now := time.Now()
	t.Phase = pb.TablePhase_PHASE_BIDDING
	t.CurrentTurnSeat = t.FirstBidSeat
	t.TurnStartedAt = now
	t.TurnDeadlineMs = now.Add(t.timing.BidTimeout).UnixMilli()

	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(&pb.SwapThreeNotify{
				TableId:            t.ID,
				SeatIndex:          idx,
				AllDone:            true,
				ReceivedCards:      received[i],
				Phase:              t.Phase,
				NextTurnSeat:       t.CurrentTurnSeat,
				TurnDeadlineUnixMs: t.TurnDeadlineMs,
			})
		}
	}
	for sp := range t.Spectators {
		_ = sp.Send(&pb.SwapThreeNotify{
			TableId:            t.ID,
			SeatIndex:          idx,
			AllDone:            true,
			Phase:              t.Phase,
			NextTurnSeat:       t.CurrentTurnSeat,
			TurnDeadlineUnixMs: t.TurnDeadlineMs,
		})
	}
	t.broadcastSnapshotsExceptLocked(-1)
	return nil
}

func (t *Table) tick(ctx context.Context, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	nowMs := now.UnixMilli()
	elapsed := now.Sub(t.TurnStartedAt)
	capSeats := t.seatCap()

	switch t.Phase {
	case pb.TablePhase_PHASE_SWAP_THREE:
		for i := int32(0); i < capSeats; i++ {
			seat := t.Seats[i]
			if seat == nil || seat.SwapSubmitted {
				continue
			}
			shouldAuto := (seat.IsBot && elapsed >= t.timing.BotThinkDelay) ||
				(seat.Trusteeship && elapsed >= t.timing.TrusteeshipDelay) ||
				nowMs >= t.TurnDeadlineMs
			if shouldAuto {
				pick := rules.PickSwapThreeCards(seat.Hand)
				_ = t.handleSwapThreeLocked(i, pick)
			}
		}

	case pb.TablePhase_PHASE_BIDDING:
		idx := t.CurrentTurnSeat
		if idx < 0 || idx >= capSeats || t.Seats[idx] == nil {
			return
		}
		seat := t.Seats[idx]
		shouldAuto := (seat.IsBot && elapsed >= t.timing.BotThinkDelay) ||
			(seat.Trusteeship && elapsed >= t.timing.TrusteeshipDelay) ||
			nowMs >= t.TurnDeadlineMs
		if shouldAuto {
			score := int32(0)
			if seat.IsBot && (t.isGrabMode() || t.HighestBid < 3) {
				score = t.decideBotBidLocked(seat)
			}
			_ = t.handleBidLocked(idx, score)
		}

	case pb.TablePhase_PHASE_DOUBLING:
		for i := int32(0); i < capSeats; i++ {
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

	case pb.TablePhase_PHASE_REDOUBLING:
		ll := t.LandlordSeat
		if ll < 0 || ll >= capSeats || t.Seats[ll] == nil {
			return
		}
		seat := t.Seats[ll]
		shouldAuto := (seat.IsBot && elapsed >= t.timing.BotThinkDelay) ||
			(seat.Trusteeship && elapsed >= t.timing.TrusteeshipDelay) ||
			nowMs >= t.TurnDeadlineMs
		if shouldAuto {
			choice := pb.DoubleChoice_DOUBLE_NONE
			if seat.IsBot {
				highCards := 0
				for _, c := range seat.Hand {
					if rules.Rank(c) >= 12 {
						highCards++
					}
				}
				if highCards >= 4 {
					choice = pb.DoubleChoice_DOUBLE_REDOUBLE_X2
				}
			}
			_ = t.handleRedoubleLocked(ll, choice)
		}

	case pb.TablePhase_PHASE_PLAYING:
		idx := t.CurrentTurnSeat
		if idx < 0 || idx >= capSeats || t.Seats[idx] == nil {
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
			var cards []uint32
			var pass bool
			if t.isTeam2v2() && t.LastPlaySeat >= 0 && t.LastPlaySeat != idx &&
				(t.LastPlaySeat%2) == (idx%2) && t.Seats[t.LastPlaySeat] != nil && len(t.Seats[t.LastPlaySeat].Hand) == 0 {
				// Smart 2v2 partner: never waste cards beating a finished teammate; pass to set up 接风!
				pass = true
			} else if t.isTwoDeck() {
				cards, pass = rules.FindAutoPlayTwoDeck(seat.Hand, prev)
			} else {
				cards, pass = rules.FindAutoPlayWithLaizi(seat.Hand, prev, t.activeLaiziRanks())
			}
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
	if t.isGrabMode() {
		if t.GrabCallerSeat < 0 {
			if highCards >= 3 {
				return 1
			}
			return 0
		}
		if t.Mode == pb.RoomMode_ROOM_MODE_TWO_PLAYER {
			if highCards >= 4 && t.GrabCount < 2 {
				return 1
			}
			return 0
		}
		if highCards >= 4 {
			return 1
		}
		return 0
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
	seat := t.Seats[idx]
	now := time.Now()
	t.TurnStartedAt = now
	landlordConfirmed := false
	isGrabAction := false

	if t.isGrabMode() {
		isGrabAction = t.GrabCallerSeat >= 0
		t.BidTurnsTaken++
		if score > 0 {
			if !isGrabAction {
				t.GrabCallerSeat = idx
				t.HighestBid = 1
				t.HighestBidSeat = idx
				seat.BidScore = 1
			} else {
				t.GrabCount++
				if t.Multiplier < 1 {
					t.Multiplier = 1
				}
				t.Multiplier *= 2
				t.HighestBid = 1
				t.HighestBidSeat = idx
				seat.BidScore = 2
				if t.Mode == pb.RoomMode_ROOM_MODE_TWO_PLAYER && t.LetCards < 4 {
					t.LetCards++
				}
			}
		} else {
			seat.BidScore = 0
		}

		if t.Mode == pb.RoomMode_ROOM_MODE_TWO_PLAYER {
			if !isGrabAction {
				if t.BidTurnsTaken >= 2 {
					landlordConfirmed = true
				} else {
					t.CurrentTurnSeat = (idx + 1) % 2
				}
			} else {
				if score == 0 || t.GrabCount >= 4 {
					landlordConfirmed = true
				} else {
					t.CurrentTurnSeat = (idx + 1) % 2
				}
			}
		} else {
			if t.BidTurnsTaken < 3 {
				t.CurrentTurnSeat = (idx + 1) % 3
			} else if t.BidTurnsTaken == 3 {
				if t.GrabCallerSeat < 0 || t.GrabCount == 0 {
					landlordConfirmed = true
				} else {
					t.CurrentTurnSeat = t.GrabCallerSeat
				}
			} else {
				landlordConfirmed = true
			}
		}
	} else {
		if score > 0 && score <= t.HighestBid {
			return fmt.Errorf("bid score %d must exceed current highest bid %d", score, t.HighestBid)
		}
		seat.BidScore = score
		t.BidTurnsTaken++
		if score > t.HighestBid {
			t.HighestBid = score
			t.HighestBidSeat = idx
		}
		if score == 3 || t.BidTurnsTaken >= int(t.seatCap()) {
			landlordConfirmed = true
		} else {
			t.CurrentTurnSeat = (t.CurrentTurnSeat + 1) % t.seatCap()
		}
	}

	if landlordConfirmed {
		if t.HighestBidSeat < 0 {
			t.HighestBid = 1
			t.HighestBidSeat = t.FirstBidSeat
		}
		t.LandlordSeat = t.HighestBidSeat
		if t.Multiplier < 1 {
			t.Multiplier = 1
		}
		if !t.isGrabMode() {
			t.Multiplier *= t.HighestBid
		}
		// Bottom-card bonus ("掀底牌翻倍": Dual Jokers / Leopard / Straight Flush / Flush / Straight / Single Joker)!
		bonusMult, bonusLabel := rules.EvaluateBottomBonus(t.BottomCards)
		t.BottomBonusMult = bonusMult
		t.BottomBonusLabel = bonusLabel
		if bonusMult > 1 {
			t.Multiplier *= bonusMult
			if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
				t.PotBeans += t.BaseScore * int64(bonusMult)
			}
		}
		t.applyMultiplierCapLocked()

		ll := t.Seats[t.LandlordSeat]
		ll.Hand = append(ll.Hand, t.BottomCards...)
		rules.SortCardsDesc(ll.Hand)

		// Reveal Di-Laizi (or Single Laizi) once landlord is confirmed.
		if t.Mode == pb.RoomMode_ROOM_MODE_LAIZI {
			seed := t.DeckSeed
			if seed != 0 {
				t.DeckSeed++
			}
			t.DiLaiziRank = int32(rules.PickRandomLaiziRank(seed, -1))
		} else if t.Mode == pb.RoomMode_ROOM_MODE_TIANDI_LAIZI {
			seed := t.DeckSeed
			if seed != 0 {
				t.DeckSeed++
			}
			t.DiLaiziRank = int32(rules.PickRandomLaiziRank(seed, int(t.TianLaiziRank)))
		}

		t.Phase = pb.TablePhase_PHASE_DOUBLING
		t.CurrentTurnSeat = -1
		t.TurnDeadlineMs = now.Add(t.timing.DoubleTimeout).UnixMilli()
	} else {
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
		DiLaiziRank:        t.DiLaiziRank,
		LetCards:           t.LetCards,
		GrabCount:          t.GrabCount,
		IsGrabAction:       isGrabAction,
		BottomBonusMult:    t.BottomBonusMult,
		BottomBonusLabel:   t.BottomBonusLabel,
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
	idx := t.findPlayerSeatLocked(playerID)
	if idx < 0 {
		return errors.New("seat not found")
	}
	if t.Phase == pb.TablePhase_PHASE_REDOUBLING {
		if idx != t.LandlordSeat {
			return errors.New("only landlord can counter-double in redoubling phase")
		}
		return t.handleRedoubleLocked(idx, choice)
	}
	if t.Phase != pb.TablePhase_PHASE_DOUBLING {
		return errors.New("table is not in doubling phase")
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
	t.applyMultiplierCapLocked()

	allDone := true
	capSeats := t.seatCap()
	anyFarmerDoubled := false
	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s == nil {
			continue
		}
		if !s.DoubleActed {
			allDone = false
		}
		if i != t.LandlordSeat && (s.DoubleChoice == pb.DoubleChoice_DOUBLE_X2 || s.DoubleChoice == pb.DoubleChoice_DOUBLE_SUPER_X4) {
			anyFarmerDoubled = true
		}
	}
	if allDone {
		now := time.Now()
		// Huanle & JJ classic counter-double: if any Farmer doubled, give Landlord a chance to counter-double ("回敬反加倍 ×2")!
		if !t.isTeam2v2() && t.LandlordSeat >= 0 && anyFarmerDoubled && t.Seats[t.LandlordSeat] != nil {
			t.Phase = pb.TablePhase_PHASE_REDOUBLING
			t.CurrentTurnSeat = t.LandlordSeat
			t.TurnStartedAt = now
			t.TurnDeadlineMs = now.Add(t.timing.DoubleTimeout).UnixMilli()
			t.broadcastLocked(&pb.DoubleNotify{
				TableId:            t.ID,
				SeatIndex:          idx,
				Choice:             choice,
				Multiplier:         t.Multiplier,
				AllDone:            false,
				NextTurnSeat:       t.LandlordSeat,
				Phase:              t.Phase,
				TurnDeadlineUnixMs: t.TurnDeadlineMs,
			})
			return nil
		}

		t.Phase = pb.TablePhase_PHASE_PLAYING
		if t.isTeam2v2() || t.LandlordSeat < 0 {
			t.CurrentTurnSeat = t.FirstBidSeat
		} else {
			t.CurrentTurnSeat = t.LandlordSeat
		}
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

func (t *Table) handleRedoubleLocked(idx int32, choice pb.DoubleChoice) error {
	seat := t.Seats[idx]
	applied := pb.DoubleChoice_DOUBLE_NONE
	if choice == pb.DoubleChoice_DOUBLE_REDOUBLE_X2 || choice == pb.DoubleChoice_DOUBLE_X2 || choice == pb.DoubleChoice_DOUBLE_SUPER_X4 {
		applied = pb.DoubleChoice_DOUBLE_REDOUBLE_X2
		seat.DoubleChoice = applied
		t.Multiplier *= 2
		t.applyMultiplierCapLocked()
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore
		}
	}
	now := time.Now()
	t.Phase = pb.TablePhase_PHASE_PLAYING
	t.CurrentTurnSeat = t.LandlordSeat
	t.LastPlaySeat = -1
	t.LastPlayEval = rules.Evaluation{}
	t.LastPlayCards = nil
	t.PassStreak = 0
	t.TurnStartedAt = now
	t.TurnDeadlineMs = now.Add(t.timing.PlayTimeout).UnixMilli()

	t.broadcastLocked(&pb.DoubleNotify{
		TableId:            t.ID,
		SeatIndex:          idx,
		Choice:             applied,
		Multiplier:         t.Multiplier,
		AllDone:            true,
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
	if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE && idx == 0 {
		// Record lightweight snapshot right before human puzzle move for free unlimited Undo ("悔牌一步")!
		var snap puzzleSnapshot
		for i := 0; i < 3; i++ {
			if t.Seats[i] != nil {
				snap.Hands[i] = append([]uint32(nil), t.Seats[i].Hand...)
			}
		}
		snap.LastPlaySeat = t.LastPlaySeat
		snap.LastPlayEval = t.LastPlayEval
		snap.LastPlayCards = append([]uint32(nil), t.LastPlayCards...)
		snap.PassStreak = t.PassStreak
		snap.PlayedHistory = append([]uint32(nil), t.PlayedHistory...)
		snap.Multiplier = t.Multiplier
		snap.BombCount = t.BombCount
		snap.RocketCount = t.RocketCount
		t.puzzleUndoHistory = append(t.puzzleUndoHistory, snap)
	}
	resp, err := t.handlePlayLocked(ctx, idx, req)
	if err != nil || !resp.GetOk() {
		if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE && idx == 0 && len(t.puzzleUndoHistory) > 0 {
			t.puzzleUndoHistory = t.puzzleUndoHistory[:len(t.puzzleUndoHistory)-1]
		}
	}
	return resp, err
}

func (t *Table) handlePlayLocked(ctx context.Context, idx int32, req *pb.PlayCardsReq) (*pb.PlayCardsResp, error) {
	seat := t.Seats[idx]
	isFreeLead := t.LastPlaySeat == -1 || t.LastPlaySeat == idx
	now := time.Now()
	capSeats := t.seatCap()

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
		isNewTrick := false
		isJiefeng := false
		var nextSeat int32
		if t.isTeam2v2() {
			activeCnt := t.activeSeatsCountLocked()
			prevLast := t.LastPlaySeat
			lastFinished := prevLast >= 0 && t.Seats[prevLast] != nil && len(t.Seats[prevLast].Hand) == 0
			nextSeat = t.nextActiveSeatLocked(idx)
			if lastFinished && t.PassStreak >= activeCnt {
				// 2v2 队友接风 (Partner Wind Relay): nobody beat the finished player's final play!
				isNewTrick = true
				isJiefeng = true
				t.PassStreak = 0
				t.LastPlaySeat = -1
				t.LastPlayEval = rules.Evaluation{}
				t.LastPlayCards = nil
				teammate := (prevLast + 2) % 4
				if t.Seats[teammate] != nil && len(t.Seats[teammate].Hand) > 0 {
					nextSeat = teammate
				}
			} else if !lastFinished && t.PassStreak >= activeCnt-1 {
				isNewTrick = true
				t.PassStreak = 0
				t.LastPlaySeat = -1
				t.LastPlayEval = rules.Evaluation{}
				t.LastPlayCards = nil
			}
		} else {
			nextSeat = (idx + 1) % capSeats
			if t.PassStreak >= int(capSeats)-1 {
				isNewTrick = true
				t.PassStreak = 0
				t.LastPlaySeat = -1
				t.LastPlayEval = rules.Evaluation{}
				t.LastPlayCards = nil
			}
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
			IsJiefeng:          isJiefeng,
		})
		return &pb.PlayCardsResp{Ok: true, HandType: pb.HandType_HAND_PASS}, nil
	}

	cards := append([]uint32(nil), req.GetCards()...)
	if !rules.ContainsAll(seat.Hand, cards) {
		return &pb.PlayCardsResp{Ok: false, ErrMsg: "cards not in hand"}, nil
	}
	prevEval := t.LastPlayEval
	if isFreeLead {
		prevEval = rules.Evaluation{}
	}
	var eval rules.Evaluation
	if t.isTwoDeck() {
		eval = rules.ClassifyTwoDeck(cards)
		if eval.Type == pb.HandType_HAND_INVALID {
			return &pb.PlayCardsResp{Ok: false, ErrMsg: "invalid card combination"}, nil
		}
		if !isFreeLead && !rules.CanBeatTwoDeck(prevEval, eval) {
			return &pb.PlayCardsResp{Ok: false, ErrMsg: "played cards do not beat previous hand"}, nil
		}
	} else {
		laiziRanks := t.activeLaiziRanks()
		eval = rules.ClassifyForBeatWithLaizi(cards, prevEval, laiziRanks)
		if eval.Type == pb.HandType_HAND_INVALID {
			if isFreeLead || rules.ClassifyWithLaizi(cards, laiziRanks).Type == pb.HandType_HAND_INVALID {
				return &pb.PlayCardsResp{Ok: false, ErrMsg: "invalid card combination"}, nil
			}
			return &pb.PlayCardsResp{Ok: false, ErrMsg: "played cards do not beat previous hand"}, nil
		}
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

	switch eval.Type {
	case pb.HandType_HAND_SOFT_BOMB, pb.HandType_HAND_BOMB, pb.HandType_HAND_BOMB_5:
		t.BombCount++
		seat.BombsInRound++
		t.Multiplier *= 2
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 2
		}
	case pb.HandType_HAND_BOMB_6:
		t.BombCount++
		seat.BombsInRound++
		t.Multiplier *= 3
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 3
		}
	case pb.HandType_HAND_BOMB_7, pb.HandType_HAND_BOMB_8, pb.HandType_HAND_PURE_LAIZI_BOMB:
		t.BombCount++
		seat.BombsInRound++
		t.Multiplier *= 4
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 4
		}
	case pb.HandType_HAND_ROCKET:
		t.RocketCount++
		seat.BombsInRound++
		t.Multiplier *= 2
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 4
		}
	case pb.HandType_HAND_HEAVEN_ROCKET:
		t.RocketCount++
		seat.BombsInRound++
		t.Multiplier *= 4
		if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
			t.PotBeans += t.BaseScore * 8
		}
	}
	t.applyMultiplierCapLocked()

	var roundEnded bool
	var nextSeat int32
	if t.isTeam2v2() {
		mate := (idx + 2) % 4
		roundEnded = len(seat.Hand) == 0 && t.Seats[mate] != nil && len(t.Seats[mate].Hand) == 0
		if roundEnded {
			nextSeat = -1
		} else {
			nextSeat = t.nextActiveSeatLocked(idx)
		}
	} else {
		roundEnded = len(seat.Hand) == 0 ||
			(t.Mode == pb.RoomMode_ROOM_MODE_TWO_PLAYER && idx != t.LandlordSeat && len(seat.Hand) <= int(t.LetCards))
		nextSeat = (idx + 1) % capSeats
		if roundEnded {
			nextSeat = -1
		}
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

	if t.isTeam2v2() && !roundEnded {
		// Keep teammate's visible partner-hand strip synced live!
		mate := (idx + 2) % 4
		if t.Seats[mate] != nil && t.Seats[mate].Sink != nil {
			_ = t.Seats[mate].Sink.Send(t.buildSnapshotLocked(mate, false))
		}
	}

	if roundEnded {
		t.settleRoundLocked(ctx, idx)
	}
	return &pb.PlayCardsResp{Ok: true, HandType: eval.Type}, nil
}

func (t *Table) startRoundLocked() {
	now := time.Now()
	capSeats := t.seatCap()
	t.RoundNo++
	t.Phase = pb.TablePhase_PHASE_BIDDING
	t.Multiplier = 1
	t.MultiplierCapped = false
	t.HighestBid = 0
	t.HighestBidSeat = -1
	t.BidTurnsTaken = 0
	t.GrabCallerSeat = -1
	t.GrabCount = 0
	t.GrabReclaimed = false
	t.LetCards = 0
	t.TianLaiziRank = -1
	t.DiLaiziRank = -1
	t.LandlordSeat = -1
	t.LastPlaySeat = -1
	t.LastPlayEval = rules.Evaluation{}
	t.LastPlayCards = nil
	t.PlayedHistory = nil
	t.ReplayActions = nil
	t.PassStreak = 0
	t.BottomBonusMult = 1
	t.BottomBonusLabel = ""
	t.BombCount = 0
	t.RocketCount = 0
	t.PotBeans = 0

	var deck []uint32
	switch t.Mode {
	case pb.RoomMode_ROOM_MODE_NO_SHUFFLE:
		deck = rules.NewNoShuffleDeck(t.DeckSeed)
	case pb.RoomMode_ROOM_MODE_TWO_PLAYER:
		deck = rules.NewTwoPlayerDeck(t.DeckSeed)
	case pb.RoomMode_ROOM_MODE_FOUR_PLAYER:
		deck = rules.NewTwoDeckShuffled(t.DeckSeed)
	default:
		deck = rules.NewShuffledDeck(t.DeckSeed)
	}
	if t.DeckSeed != 0 {
		t.DeckSeed++
	}

	// Reveal Tian-Laizi at deal in TianDi-Laizi mode.
	if t.Mode == pb.RoomMode_ROOM_MODE_TIANDI_LAIZI {
		seed := t.DeckSeed
		if seed != 0 {
			t.DeckSeed++
		}
		t.TianLaiziRank = int32(rules.PickRandomLaiziRank(seed, -1))
	}

	if t.FixedFirstBidSeat >= 0 {
		t.FirstBidSeat = t.FixedFirstBidSeat % capSeats
	} else {
		t.FirstBidSeat = int32((t.RoundNo - 1) % uint32(capSeats))
	}
	t.TurnStartedAt = now
	t.TurnDeadlineMs = now.Add(t.timing.BidTimeout).UnixMilli()
	if t.Mode == pb.RoomMode_ROOM_MODE_SWAP_THREE {
		t.Phase = pb.TablePhase_PHASE_SWAP_THREE
		t.CurrentTurnSeat = -1
	} else if t.isTeam2v2() {
		// 2v2 Partnership skips landlord bidding and goes straight into Doubling!
		t.Phase = pb.TablePhase_PHASE_DOUBLING
		t.CurrentTurnSeat = -1
		t.TurnDeadlineMs = now.Add(t.timing.DoubleTimeout).UnixMilli()
	} else {
		t.Phase = pb.TablePhase_PHASE_BIDDING
		t.CurrentTurnSeat = t.FirstBidSeat
	}

	if t.isTeam2v2() {
		// 54 cards balanced 27 vs 27: Seat 0 (14) + Seat 2 (13) vs Seat 1 (14) + Seat 3 (13)
		slices := [4][2]int{{0, 14}, {14, 28}, {28, 41}, {41, 54}}
		for i := 0; i < 4; i++ {
			hand := append([]uint32(nil), deck[slices[i][0]:slices[i][1]]...)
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
			s.SwapSubmitted = false
			s.SwapCards = nil
			s.Ready = false
		}
		t.BottomCards = nil
	} else if t.isTwoDeck() {
		// 4-player 108-card two-deck: 25 each (100) + 8 bottom cards
		for i := 0; i < 4; i++ {
			hand := append([]uint32(nil), deck[i*25:(i+1)*25]...)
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
			s.SwapSubmitted = false
			s.SwapCards = nil
			s.Ready = false
		}
		t.BottomCards = append([]uint32(nil), deck[100:108]...)
		rules.SortCardsDesc(t.BottomCards)
	} else {
		for i := 0; i < int(capSeats); i++ {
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
			s.SwapSubmitted = false
			s.SwapCards = nil
			s.Ready = false
		}
		bottomStart := int(capSeats) * 17
		t.BottomCards = append([]uint32(nil), deck[bottomStart:bottomStart+3]...)
		rules.SortCardsDesc(t.BottomCards)
	}

	for i := 0; i < int(capSeats); i++ {
		s := t.Seats[i]
		if s != nil {
			s.OpenHandMult = 0
		}
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(&pb.DealCardsNotify{
				TableId:            t.ID,
				RoundNo:            t.RoundNo,
				MySeat:             int32(i),
				MyHand:             append([]uint32(nil), s.Hand...),
				FirstBidSeat:       t.FirstBidSeat,
				BaseScore:          t.BaseScore,
				TurnDeadlineUnixMs: t.TurnDeadlineMs,
				TianLaiziRank:      t.TianLaiziRank,
				Phase:              t.Phase,
				RequiredSeats:      capSeats,
			})
		}
	}
	// Trigger any pre-deal armed "明牌开始 ×5"!
	anyPreOpen := false
	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s != nil && s.PreOpenHand {
			s.PreOpenHand = false
			s.OpenHand = true
			s.OpenHandMult = 5
			t.Multiplier *= 5
			t.applyMultiplierCapLocked()
			if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
				t.PotBeans += t.BaseScore * 2
			}
			anyPreOpen = true
			t.broadcastLocked(&pb.OpenHandNotify{
				TableId:      t.ID,
				SeatIndex:    i,
				Cards:        append([]uint32(nil), s.Hand...),
				Multiplier:   t.Multiplier,
				PotBeans:     t.PotBeans,
				OpenHandMult: 5,
			})
		}
	}
	if t.isTeam2v2() || anyPreOpen {
		// Push personalized snapshot immediately so teammates / open-hand cards sync right at deal!
		t.broadcastSnapshotsExceptLocked(-1)
	} else {
		for sp := range t.Spectators {
			_ = sp.Send(t.buildSnapshotLocked(-1, true))
		}
	}
}

func (t *Table) settleRoundLocked(ctx context.Context, winnerSeat int32) {
	t.Phase = pb.TablePhase_PHASE_SETTLED
	t.CurrentTurnSeat = -1
	capSeats := t.seatCap()

	landlordWon := winnerSeat == t.LandlordSeat
	winTeam := int32(-1)
	if t.isTeam2v2() {
		winTeam = winnerSeat % 2
		landlordWon = winTeam == 0
	}
	spring := false
	antiSpring := false
	if t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE {
		if t.isTeam2v2() {
			// 2v2 双游完胜: both teammates finished before EITHER opponent emptied their hand!
			oppTeam := 1 - winTeam
			oppA, oppB := t.Seats[oppTeam], t.Seats[oppTeam+2]
			if oppA != nil && oppB != nil && len(oppA.Hand) > 0 && len(oppB.Hand) > 0 {
				spring = true
			}
		} else if landlordWon {
			spring = true
			for i := int32(0); i < capSeats; i++ {
				if i != t.LandlordSeat && t.Seats[i] != nil && t.Seats[i].PlayCount > 0 {
					spring = false
					break
				}
			}
		} else {
			if t.LandlordSeat >= 0 && t.Seats[t.LandlordSeat] != nil && t.Seats[t.LandlordSeat].PlayCount <= 1 {
				antiSpring = true
			}
		}
		if spring || antiSpring {
			t.Multiplier *= 2
			t.applyMultiplierCapLocked()
			t.PotBeans += t.BaseScore * 3
		}
	}

	var puzzleBonus int64
	if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE && landlordWon && t.Seats[0] != nil {
		puzzleBonus, _ = t.st.MarkPuzzleCleared(t.Seats[0].PlayerID, t.PuzzleID, t.PuzzleReward)
	}

	unitDelta := t.BaseScore * int64(t.Multiplier)
	results := make([]*pb.SeatSettleResult, 0, capSeats)
	replaySeats := make([]store.ReplaySeatSummary, 0, capSeats)
	seatTourneyOutcomes := make(map[int32]TourneyStageOutcome, capSeats)
	seatJJOutcomes := make(map[int32]JJCupRoundOutcome, capSeats)

	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s == nil {
			continue
		}
		isLandlord := !t.isTeam2v2() && i == t.LandlordSeat
		var isWinner bool
		if t.isTeam2v2() {
			isWinner = (i % 2) == winTeam
		} else {
			isWinner = (landlordWon && isLandlord) || (!landlordWon && !isLandlord)
		}
		var delta int64
		var potBonus int64
		if t.Mode == pb.RoomMode_ROOM_MODE_PUZZLE {
			if i == 0 && landlordWon {
				delta = puzzleBonus
			}
		} else if t.isTeam2v2() {
			// 2v2 zero-sum settlement: winning team +unitDelta each (+ half pot), losing team -unitDelta each
			if isWinner {
				delta = unitDelta
				potBonus = t.PotBeans / 2
			} else {
				delta = -unitDelta
			}
		} else if capSeats == 2 {
			// Two-player zero-sum settlement: winner takes unitDelta + potBeans
			if isWinner {
				delta = unitDelta
				potBonus = t.PotBeans
			} else {
				delta = -unitDelta
			}
		} else if capSeats == 4 {
			// 4-player 1v3 zero-sum settlement: Landlord ±3*unitDelta, 3 Farmers ∓1*unitDelta
			if isLandlord {
				if landlordWon {
					delta = unitDelta * 3
					potBonus = t.PotBeans
				} else {
					delta = -unitDelta * 3
				}
			} else {
				if landlordWon {
					delta = -unitDelta
				} else {
					delta = unitDelta
					potBonus = t.PotBeans / 3
				}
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
		if !s.IsBot && t.Mode != pb.RoomMode_ROOM_MODE_PUZZLE && t.JJCupID == "" {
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
		} else if !s.IsBot && t.JJCupID != "" {
			// JJ Sit & Go Cup uses tournament points during prelim/finals; real beans are awarded on Finals completion!
			p := t.st.GetPlayer(s.PlayerID)
			s.Beans = p.Beans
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

		if t.JJCupID != "" && !s.IsBot && t.onJJCupRoundEnd != nil {
			jjOut := t.onJJCupRoundEnd(ctx, t.ID, t.RoundNo, t.JJCupID, s.PlayerID, s.Nickname, delta)
			seatJJOutcomes[i] = jjOut
			if jjOut.RewardBeans > 0 {
				p := t.st.GetPlayer(s.PlayerID)
				s.Beans = p.Beans
				potBonus += jjOut.RewardBeans
			}
		}

		if t.TournamentID != "" && t.onTourneyStageEnd != nil {
			out := t.onTourneyStageEnd(ctx, t.ID, t.RoundNo, t.TournamentID, t.TournamentStage, s.PlayerID, s.Nickname, isWinner, s.IsBot)
			seatTourneyOutcomes[i] = out
			if !s.IsBot && out.ImmediateBeans > 0 {
				p := t.st.GetPlayer(s.PlayerID)
				s.Beans = p.Beans
				potBonus += out.ImmediateBeans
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

	baseNotify := &pb.RoundSettleNotify{
		TableId:               t.ID,
		RoundNo:               t.RoundNo,
		LandlordWon:           landlordWon,
		Spring:                spring,
		AntiSpring:            antiSpring,
		BombCount:             t.BombCount,
		RocketCount:           t.RocketCount,
		BaseScore:             t.BaseScore,
		FinalMultiplier:       t.Multiplier,
		MaxMultiplier:         t.MaxMultiplier,
		MultiplierCapped:      t.MultiplierCapped,
		Results:               results,
		PuzzleId:              t.PuzzleID,
		PuzzleBonusBeans:      puzzleBonus,
		PotBeans:              t.PotBeans,
		TournamentId:          t.TournamentID,
		TournamentPrizeBeans:  t.TournamentPrize,
		TournamentStage:       t.TournamentStage,
		TournamentTotalStages: t.TournamentTotalStages,
		TournamentStageName:   t.TournamentStageName,
		TournamentStageMult:   t.TournamentStageMult,
		JjCupId:               t.JJCupID,
		JjCupStageLabel:       t.JJCupStageLabel,
	}

	if t.TournamentID == "" && t.JJCupID == "" {
		t.broadcastLocked(baseNotify)
		return
	}

	// Send personalized tournament / JJ Cup promotion, elimination, or finals outcome to each seat!
	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s == nil || s.Sink == nil {
			continue
		}
		perSeat := proto.Clone(baseNotify).(*pb.RoundSettleNotify)
		if out, ok := seatTourneyOutcomes[i]; ok {
			perSeat.TournamentCanAdvance = out.CanAdvance
			perSeat.TournamentIsChampion = out.IsChampion
			perSeat.TournamentPendingBeans = out.PendingBeans
			perSeat.TournamentPendingTickets = out.PendingTickets
			perSeat.TournamentPendingMasterPts = out.PendingMasterPts
			perSeat.TournamentGuaranteedBeans = out.GuaranteedBeans
			perSeat.TournamentGuaranteedTickets = out.GuaranteedTickets
		}
		if jj, ok := seatJJOutcomes[i]; ok {
			perSeat.JjCupId = jj.CupID
			perSeat.JjCupStageLabel = jj.StageLabel
			perSeat.JjCupScore = jj.Score
			perSeat.JjCupRank = jj.Rank
			perSeat.JjCupAlive = jj.Alive
			perSeat.JjCupCutLine = jj.CutLine
			perSeat.JjCupCanContinue = jj.CanContinue
			perSeat.JjCupFinished = jj.Finished
			perSeat.JjCupRewardBeans = jj.RewardBeans
			perSeat.JjCupRewardTickets = jj.RewardTickets
			perSeat.JjCupRewardMasterPts = jj.RewardMasterPts
		}
		_ = s.Sink.Send(perSeat)
	}
	for sp := range t.Spectators {
		_ = sp.Send(baseNotify)
	}
}

func (t *Table) freeSeatLocked() int32 {
	capSeats := t.seatCap()
	for i := int32(0); i < capSeats; i++ {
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
	capSeats := t.seatCap()
	for i := int32(0); i < capSeats; i++ {
		if t.Seats[i] != nil && t.Seats[i].PlayerID == playerID {
			return i
		}
	}
	return -1
}

func (t *Table) allThreeReadyLocked() bool {
	capSeats := int(t.seatCap())
	for i := 0; i < capSeats; i++ {
		if t.Seats[i] == nil || !t.Seats[i].Ready {
			return false
		}
	}
	return true
}

func (t *Table) buildSnapshotLocked(viewerSeat int32, isSpectator bool) *pb.TableSnapshotNotify {
	capSeats := t.seatCap()
	seats := make([]*pb.SeatInfo, 0, capSeats)
	sharedTheme := ""
	sharedOwner := ""
	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s == nil {
			continue
		}
		avatarFrame := ""
		chatBubble := ""
		if !s.IsBot && t.st != nil {
			prof := t.st.GetPlayer(s.PlayerID)
			avatarFrame = prof.EquippedFrame
			chatBubble = prof.EquippedBubble
			// Multiplayer room visual sharing: any seated owner of a premium room theme shares it with the whole table!
			if (prof.EquippedTheme == "theme_cny_fortune" || prof.EquippedTheme == "theme_peach_garden") &&
				(sharedTheme == "" || prof.EquippedTheme == "theme_cny_fortune") {
				sharedTheme = prof.EquippedTheme
				sharedOwner = s.Nickname
			}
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
			OpenHandMult:    s.OpenHandMult,
			PreOpenHand:     s.PreOpenHand,
			RankTitle:       t.seatRankTitleLocked(s),
			WinStreak:       t.seatWinStreakLocked(s),
			AvatarFrameId:   avatarFrame,
			ChatBubbleId:    chatBubble,
			TeamId:          t.seatTeam(i),
		}
		isTeammateVision := t.isTeam2v2() && !isSpectator && viewerSeat >= 0 && i != viewerSeat && (i%2) == (viewerSeat%2)
		if s.OpenHand || isTeammateVision {
			info.OpenHandCards = append([]uint32(nil), s.Hand...)
		}
		seats = append(seats, info)
	}
	mySwapSubmitted := false
	if !isSpectator && viewerSeat >= 0 && viewerSeat < capSeats && t.Seats[viewerSeat] != nil {
		mySwapSubmitted = t.Seats[viewerSeat].SwapSubmitted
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
		TianLaiziRank:      t.TianLaiziRank,
		DiLaiziRank:        t.DiLaiziRank,
		RequiredSeats:      capSeats,
		LetCards:           t.LetCards,
		GrabMode:           t.isGrabMode(),
		GrabCount:          t.GrabCount,
		GrabCallerSeat:     t.GrabCallerSeat,
		MySwapSubmitted:    mySwapSubmitted,
		TournamentId:          t.TournamentID,
		TournamentStage:       t.TournamentStage,
		TournamentTotalStages: t.TournamentTotalStages,
		TournamentStageName:   t.TournamentStageName,
		TournamentStageMult:   t.TournamentStageMult,
		BottomBonusMult:       t.BottomBonusMult,
		BottomBonusLabel:      t.BottomBonusLabel,
		MaxMultiplier:         t.MaxMultiplier,
		JjCupId:               t.JJCupID,
		JjCupStageLabel:       t.JJCupStageLabel,
		JjCupCutLine:          t.JJCupCutLine,
		JjCupScore:            t.JJCupScore,
		PuzzleUndoCount:       int32(len(t.puzzleUndoHistory)),
		SharedTableTheme:      sharedTheme,
		SharedThemeOwner:      sharedOwner,
	}
	if t.LandlordSeat >= 0 && len(t.BottomCards) > 0 {
		snap.BottomCards = append([]uint32(nil), t.BottomCards...)
	}
	if !isSpectator && viewerSeat >= 0 && viewerSeat < capSeats && t.Seats[viewerSeat] != nil {
		snap.MyHand = append([]uint32(nil), t.Seats[viewerSeat].Hand...)
	}
	return snap
}

func (t *Table) broadcastLocked(msg proto.Message) {
	capSeats := t.seatCap()
	for i := int32(0); i < capSeats; i++ {
		s := t.Seats[i]
		if s != nil && s.Sink != nil {
			_ = s.Sink.Send(msg)
		}
	}
	for sp := range t.Spectators {
		_ = sp.Send(msg)
	}
}

func (t *Table) broadcastSnapshotsExceptLocked(exceptSeat int32) {
	capSeats := t.seatCap()
	for i := int32(0); i < capSeats; i++ {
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
