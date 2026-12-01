package table

import (
	"context"
	"errors"
	"fmt"
	"time"

	"doudizhu_server/internal/platform"
	"doudizhu_server/internal/store"
	"doudizhu_server/pb"
)

// TournamentDef describes a multi-round escalating knockout or challenge tournament.
// Each promotion doubles BaseScore, Bean Prize Pool, Tournament Tickets (仙门奖券), and Master Points!
type TournamentDef struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Subtitle         string `json:"subtitle"`
	Mode             string `json:"mode"`
	RequiredSeats    int32  `json:"required_seats"`
	EntryFee         int64  `json:"entry_fee"`
	BaseScore        int64  `json:"base_score"`
	TotalStages      int32  `json:"total_stages"`
	MaxMultiplier    int32  `json:"max_multiplier"`
	BasePrizeBeans   int64  `json:"base_prize_beans"`
	PrizeBeans       int64  `json:"prize_beans"` // Champion total beans at final stage (BasePrizeBeans * MaxMultiplier)
	BaseTickets      int64  `json:"base_tickets"`
	ChampionTickets  int64  `json:"champion_tickets"`
	BaseMasterPoints int32  `json:"base_master_points"`
	IsChallengeMode  bool   `json:"is_challenge_mode"`
	ActiveTables     int    `json:"active_tables"`
}

// TournamentChampion records tournament champions for the Hall of Fame.
type TournamentChampion struct {
	TournamentID   string `json:"tournament_id"`
	TournamentName string `json:"tournament_name"`
	WinnerID       uint64 `json:"winner_id"`
	WinnerNickname string `json:"winner_nickname"`
	PrizeBeans     int64  `json:"prize_beans"`
	TicketsWon     int64  `json:"tickets_won"`
	WonAtUnixMs    int64  `json:"won_at_unix_ms"`
}

// TournamentRun tracks a single player's live multi-round promotion or escalating challenge run.
type TournamentRun struct {
	TournamentID      string `json:"tournament_id"`
	TournamentName    string `json:"tournament_name"`
	PlayerID          uint64 `json:"player_id"`
	CurrentStage      int32  `json:"current_stage"`
	TotalStages       int32  `json:"total_stages"`
	StageName         string `json:"stage_name"`
	StageMult         int32  `json:"stage_mult"`
	NextStageMult     int32  `json:"next_stage_mult"`
	NextBaseScore     int64  `json:"next_base_score"`
	PendingBeans      int64  `json:"pending_beans"`
	PendingTickets    int64  `json:"pending_tickets"`
	PendingMasterPts  int32  `json:"pending_master_pts"`
	GuaranteedBeans   int64  `json:"guaranteed_beans"`
	GuaranteedTickets int64  `json:"guaranteed_tickets"`
	CanAdvance        bool   `json:"can_advance"`
	UpdatedAtUnixMs   int64  `json:"updated_at_unix_ms"`
}

// TourneyStageOutcome is returned per seat when a tournament stage round settles.
type TourneyStageOutcome struct {
	Stage             int32
	TotalStages       int32
	StageName         string
	StageMult         int32
	CanAdvance        bool
	IsChampion        bool
	ImmediateBeans    int64
	ImmediateTickets  int64
	ImmediateMaster   int32
	PendingBeans      int64
	PendingTickets    int64
	PendingMasterPts  int32
	GuaranteedBeans   int64
	GuaranteedTickets int64
}

func StageMultiplier(stage int32) int32 {
	if stage <= 1 {
		return 1
	}
	if stage > 6 {
		stage = 6
	}
	return int32(1) << uint(stage-1)
}

func StageDisplayName(totalStages, stage int32) string {
	if totalStages == 3 {
		switch stage {
		case 1:
			return "初赛"
		case 2:
			return "复赛"
		default:
			return "决赛"
		}
	}
	if stage >= totalStages {
		return fmt.Sprintf("终极第%d关", stage)
	}
	return fmt.Sprintf("第%d关", stage)
}

func DefaultTournaments() []TournamentDef {
	return []TournamentDef{
		{
			ID:               "tour_quick_free",
			Name:             "青云免费晋级赛",
			Subtitle:         "3轮晋级(初赛1×→复赛2×→决赛4×) · 0豆报名 · 夺冠4000豆+80奖券",
			Mode:             "classic",
			RequiredSeats:    3,
			EntryFee:         0,
			BaseScore:        100,
			TotalStages:      3,
			MaxMultiplier:    4,
			BasePrizeBeans:   1000,
			PrizeBeans:       4000,
			BaseTickets:      20,
			ChampionTickets:  80,
			BaseMasterPoints: 30,
		},
		{
			ID:               "tour_laizi_cup",
			Name:             "仙门天地癞子晋级杯",
			Subtitle:         "3轮晋级(1×→2×→4×) · 天地双癞子 · 500豆报名 · 夺冠8000豆+160奖券",
			Mode:             "tiandi_laizi",
			RequiredSeats:    3,
			EntryFee:         500,
			BaseScore:        300,
			TotalStages:      3,
			MaxMultiplier:    4,
			BasePrizeBeans:   2000,
			PrizeBeans:       8000,
			BaseTickets:      40,
			ChampionTickets:  160,
			BaseMasterPoints: 50,
		},
		{
			ID:               "tour_2p_blitz",
			Name:             "二人极速闪电晋级杯",
			Subtitle:         "3轮晋级(1×→2×→4×) · 二人46张让牌 · 300豆报名 · 夺冠4800豆+100奖券",
			Mode:             "two_player",
			RequiredSeats:    2,
			EntryFee:         300,
			BaseScore:        200,
			TotalStages:      3,
			MaxMultiplier:    4,
			BasePrizeBeans:   1200,
			PrizeBeans:       4800,
			BaseTickets:      25,
			ChampionTickets:  100,
			BaseMasterPoints: 40,
		},
		{
			ID:               "tour_challenge_5",
			Name:             "仙门五关翻倍闯关赛",
			Subtitle:         "5关连胜翻倍(1×→2×→4×→8×→16×!) · 可见好就收或冲顶8000豆+160奖券",
			Mode:             "grab_landlord",
			RequiredSeats:    3,
			EntryFee:         200,
			BaseScore:        100,
			TotalStages:      5,
			MaxMultiplier:    16,
			BasePrizeBeans:   500,
			PrizeBeans:       8000,
			BaseTickets:      10,
			ChampionTickets:  160,
			BaseMasterPoints: 20,
			IsChallengeMode:  true,
		},
	}
}

func FindTournamentByID(id string) (TournamentDef, bool) {
	for _, td := range DefaultTournaments() {
		if td.ID == id {
			return td, true
		}
	}
	return TournamentDef{}, false
}

func (m *Manager) ListTournaments() []TournamentDef {
	defs := DefaultTournaments()
	counts := make(map[string]int, len(defs))

	m.mu.Lock()
	for _, tbl := range m.tables {
		tbl.mu.Lock()
		if tbl.TournamentID != "" && tbl.Phase != pb.TablePhase_PHASE_SETTLED {
			counts[tbl.TournamentID]++
		}
		tbl.mu.Unlock()
	}
	m.mu.Unlock()

	for i := range defs {
		defs[i].ActiveTables = counts[defs[i].ID]
	}
	return defs
}

func (m *Manager) ListTournamentChampions() []TournamentChampion {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TournamentChampion, len(m.tourneyChamps))
	copy(out, m.tourneyChamps)
	return out
}

func (m *Manager) GetActiveTournamentRun(playerID uint64) *TournamentRun {
	if playerID == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	run, ok := m.tourneyRuns[playerID]
	if !ok || run == nil {
		return nil
	}
	cp := *run
	return &cp
}

func (m *Manager) recordTournamentChampionLocked(tournamentID string, winnerID uint64, winnerNick string, prize int64, tickets int64) {
	name := tournamentID
	if td, ok := FindTournamentByID(tournamentID); ok {
		name = td.Name
	}
	rec := TournamentChampion{
		TournamentID:   tournamentID,
		TournamentName: name,
		WinnerID:       winnerID,
		WinnerNickname: winnerNick,
		PrizeBeans:     prize,
		TicketsWon:     tickets,
		WonAtUnixMs:    time.Now().UnixMilli(),
	}
	m.tourneyChamps = append([]TournamentChampion{rec}, m.tourneyChamps...)
	if len(m.tourneyChamps) > 20 {
		m.tourneyChamps = m.tourneyChamps[:20]
	}
}

// handleTournamentStageEnd resolves a seated player's promotion, championship, or guaranteed-floor payout.
func (m *Manager) handleTournamentStageEnd(ctx context.Context, tableID uint64, roundNo uint32, tournamentID string, stage int32, playerID uint64, nickname string, isWinner bool, isBot bool) TourneyStageOutcome {
	td, ok := FindTournamentByID(tournamentID)
	if !ok {
		return TourneyStageOutcome{}
	}
	if stage <= 0 {
		stage = 1
	}
	mult := StageMultiplier(stage)
	stageName := StageDisplayName(td.TotalStages, stage)

	out := TourneyStageOutcome{
		Stage:       stage,
		TotalStages: td.TotalStages,
		StageName:   stageName,
		StageMult:   mult,
	}

	// Bots don't maintain persistent runs; still record champion if bot wins final stage
	if isBot {
		if isWinner && stage >= td.TotalStages {
			out.IsChampion = true
			out.ImmediateBeans = td.BasePrizeBeans * int64(mult)
			out.ImmediateTickets = td.BaseTickets * int64(mult)
			m.mu.Lock()
			m.recordTournamentChampionLocked(tournamentID, playerID, nickname, out.ImmediateBeans, out.ImmediateTickets)
			m.mu.Unlock()
		}
		return out
	}

	m.mu.Lock()
	run := m.tourneyRuns[playerID]
	if isWinner {
		stageBeans := td.BasePrizeBeans * int64(mult)
		stageTickets := td.BaseTickets * int64(mult)
		stageMaster := td.BaseMasterPoints * mult

		if stage >= td.TotalStages {
			// Final stage victory -> Champion! Pay full escalated jackpot immediately!
			out.IsChampion = true
			out.ImmediateBeans = stageBeans
			out.ImmediateTickets = stageTickets
			out.ImmediateMaster = stageMaster
			out.PendingBeans = stageBeans
			out.PendingTickets = stageTickets
			out.PendingMasterPts = stageMaster
			delete(m.tourneyRuns, playerID)
			m.recordTournamentChampionLocked(tournamentID, playerID, nickname, stageBeans, stageTickets)
			m.mu.Unlock()

			m.payoutTournamentReward(ctx, tableID, roundNo, playerID, nickname, stageBeans, stageTickets, int(stageMaster), true, "doudizhu_tournament_champion")
			return out
		}

		// Intermediate promotion! Lock in escalated pool & offer choice: Advance (x2!) or Cashout ("见好就收")!
		guarBeans := stageBeans / 2
		guarTickets := stageTickets / 2
		nextMult := StageMultiplier(stage + 1)
		newRun := &TournamentRun{
			TournamentID:      td.ID,
			TournamentName:    td.Name,
			PlayerID:          playerID,
			CurrentStage:      stage,
			TotalStages:       td.TotalStages,
			StageName:         stageName,
			StageMult:         mult,
			NextStageMult:     nextMult,
			NextBaseScore:     td.BaseScore * int64(nextMult),
			PendingBeans:      stageBeans,
			PendingTickets:    stageTickets,
			PendingMasterPts:  stageMaster,
			GuaranteedBeans:   guarBeans,
			GuaranteedTickets: guarTickets,
			CanAdvance:        true,
			UpdatedAtUnixMs:   time.Now().UnixMilli(),
		}
		m.tourneyRuns[playerID] = newRun
		m.mu.Unlock()

		out.CanAdvance = true
		out.PendingBeans = stageBeans
		out.PendingTickets = stageTickets
		out.PendingMasterPts = stageMaster
		out.GuaranteedBeans = guarBeans
		out.GuaranteedTickets = guarTickets
		return out
	}

	// Eliminated in this stage: pay out Guaranteed Safety Floor earned from earlier promotions (if any)!
	var gBeans, gTickets int64
	var gMaster int32
	if run != nil && run.TournamentID == td.ID {
		gBeans = run.GuaranteedBeans
		gTickets = run.GuaranteedTickets
		gMaster = run.PendingMasterPts / 2
	}
	delete(m.tourneyRuns, playerID)
	m.mu.Unlock()

	if gBeans > 0 || gTickets > 0 || gMaster > 0 {
		out.ImmediateBeans = gBeans
		out.ImmediateTickets = gTickets
		out.ImmediateMaster = gMaster
		out.GuaranteedBeans = gBeans
		out.GuaranteedTickets = gTickets
		m.payoutTournamentReward(ctx, tableID, roundNo, playerID, nickname, gBeans, gTickets, int(gMaster), false, "doudizhu_tournament_floor")
	}
	return out
}

func (m *Manager) payoutTournamentReward(ctx context.Context, tableID uint64, roundNo uint32, playerID uint64, nickname string, beans int64, tickets int64, masterPts int, isChampion bool, reason string) (int64, store.PlayerRecord) {
	finalBeans := int64(-1)
	if beans > 0 {
		cur, _ := m.bridge.LoadBeans(ctx, playerID)
		b, err := m.bridge.CommitSettlement(ctx, platform.SettlementCommit{
			IdempotencyKey: fmt.Sprintf("tour-pay:%s:t%d:r%d:p%d:%d", reason, tableID, roundNo, playerID, time.Now().UnixNano()),
			TableID:        tableID,
			RoundNo:        roundNo,
			PlayerID:       playerID,
			DeltaBeans:     beans,
			FinalBeans:     cur + beans,
			Reason:         reason,
		})
		if err == nil {
			finalBeans = b
		} else {
			finalBeans = cur + beans
		}
	}
	prof := m.st.RecordTournamentAward(playerID, nickname, finalBeans, tickets, masterPts, isChampion)
	return prof.Beans, prof
}

// JoinTournament starts Stage 1 (1x) of a multi-round tournament or challenge run.
func (m *Manager) JoinTournament(ctx context.Context, playerID uint64, tournamentID string) (uint64, string, TournamentDef, *TournamentRun, error) {
	if playerID == 0 {
		return 0, "", TournamentDef{}, nil, errors.New("player_id is required")
	}
	td, ok := FindTournamentByID(tournamentID)
	if !ok {
		return 0, "", TournamentDef{}, nil, errors.New("tournament not found")
	}

	if td.EntryFee > 0 {
		beans, err := m.bridge.LoadBeans(ctx, playerID)
		if err != nil {
			return 0, "", td, nil, err
		}
		if beans < td.EntryFee {
			return 0, "", td, nil, fmt.Errorf("insufficient beans: need %d, have %d", td.EntryFee, beans)
		}
		finalBeans, err := m.bridge.CommitSettlement(ctx, platform.SettlementCommit{
			IdempotencyKey: fmt.Sprintf("tour-entry:%s:p%d:%d", td.ID, playerID, time.Now().UnixNano()),
			PlayerID:       playerID,
			DeltaBeans:     -td.EntryFee,
			FinalBeans:     beans - td.EntryFee,
			Reason:         "doudizhu_tournament_entry",
		})
		if err != nil {
			return 0, "", td, nil, err
		}
		p := m.st.GetPlayer(playerID)
		m.st.SyncPlayerIdentity(playerID, p.Nickname, p.CharacterID, p.CostumeID, finalBeans)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	run := &TournamentRun{
		TournamentID:    td.ID,
		TournamentName:  td.Name,
		PlayerID:        playerID,
		CurrentStage:    1,
		TotalStages:     td.TotalStages,
		StageName:       StageDisplayName(td.TotalStages, 1),
		StageMult:       1,
		NextStageMult:   2,
		NextBaseScore:   td.BaseScore * 2,
		CanAdvance:      false,
		UpdatedAtUnixMs: time.Now().UnixMilli(),
	}
	m.tourneyRuns[playerID] = run

	tbl := m.matchOrCreateTournamentTableLocked(td, 1)
	cp := *run
	return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute), td, &cp, nil
}

// AdvanceTournament promotes a player who won Stage K into Stage K+1 with 2x BaseScore and 2x prize pool!
func (m *Manager) AdvanceTournament(playerID uint64) (uint64, string, TournamentDef, *TournamentRun, error) {
	if playerID == 0 {
		return 0, "", TournamentDef{}, nil, errors.New("player_id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	run, ok := m.tourneyRuns[playerID]
	if !ok || run == nil || !run.CanAdvance {
		return 0, "", TournamentDef{}, nil, errors.New("当前没有可晋级的大奖赛场次")
	}
	td, ok := FindTournamentByID(run.TournamentID)
	if !ok {
		return 0, "", TournamentDef{}, nil, errors.New("tournament definition not found")
	}
	nextStage := run.CurrentStage + 1
	if nextStage > td.TotalStages {
		return 0, "", td, nil, errors.New("已达到最终决赛轮次")
	}

	nextMult := StageMultiplier(nextStage)
	run.CurrentStage = nextStage
	run.StageName = StageDisplayName(td.TotalStages, nextStage)
	run.StageMult = nextMult
	run.NextStageMult = StageMultiplier(nextStage + 1)
	run.NextBaseScore = td.BaseScore * int64(run.NextStageMult)
	run.CanAdvance = false
	run.UpdatedAtUnixMs = time.Now().UnixMilli()

	tbl := m.matchOrCreateTournamentTableLocked(td, nextStage)
	cp := *run
	return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute), td, &cp, nil
}

// CashoutTournament ("见好就收") lets a promoted player lock in and immediately collect
// their escalated pending beans, Tournament Tickets, and Master Points!
func (m *Manager) CashoutTournament(ctx context.Context, playerID uint64) (beans int64, tickets int64, masterPts int32, prof store.PlayerRecord, err error) {
	if playerID == 0 {
		return 0, 0, 0, store.PlayerRecord{}, errors.New("player_id is required")
	}
	m.mu.Lock()
	run, ok := m.tourneyRuns[playerID]
	if !ok || run == nil || !run.CanAdvance {
		m.mu.Unlock()
		return 0, 0, 0, m.st.GetPlayer(playerID), errors.New("当前没有可落袋结算的晋级奖励")
	}
	beans = run.PendingBeans
	tickets = run.PendingTickets
	masterPts = run.PendingMasterPts
	delete(m.tourneyRuns, playerID)
	m.mu.Unlock()

	p := m.st.GetPlayer(playerID)
	_, prof = m.payoutTournamentReward(ctx, 0, 0, playerID, p.Nickname, beans, tickets, int(masterPts), false, "doudizhu_tournament_cashout")
	return beans, tickets, masterPts, prof, nil
}

func (m *Manager) matchOrCreateTournamentTableLocked(td TournamentDef, stage int32) *Table {
	mult := StageMultiplier(stage)
	for _, tbl := range m.tables {
		tbl.mu.Lock()
		canJoin := tbl.TournamentID == td.ID &&
			tbl.TournamentStage == stage &&
			tbl.Phase == pb.TablePhase_PHASE_WAITING &&
			tbl.freeSeatLocked() >= 0
		tbl.mu.Unlock()
		if canJoin {
			return tbl
		}
	}
	mode := ParseRoomMode(td.Mode)
	stageBase := td.BaseScore * int64(mult)
	tbl := m.newTableLocked(mode, 0, stageBase, "")
	tbl.TournamentID = td.ID
	tbl.TournamentPrize = td.PrizeBeans
	tbl.TournamentStage = stage
	tbl.TournamentTotalStages = td.TotalStages
	tbl.TournamentStageName = StageDisplayName(td.TotalStages, stage)
	tbl.TournamentStageMult = mult
	return tbl
}
