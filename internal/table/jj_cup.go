package table

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"time"

	"doudizhu_server/internal/platform"
	"doudizhu_server/pb"
)

// JJCupDef describes an instant-start Sit & Go JJ-style fair tournament:
// Prelim "打立出局" (escalating stakes + rising elimination cut-line) ->
// Finals "定局3副决胜" (Top 3 play 3 fixed hands with rotating FirstBidSeat).
type JJCupDef struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Subtitle        string `json:"subtitle"`
	EntryFee        int64  `json:"entry_fee"`
	TotalPlayers    int32  `json:"total_players"` // 6 or 9
	InitScore       int32  `json:"init_score"`    // 1000
	InitBaseScore   int64  `json:"init_base_score"`
	InitCutLine     int32  `json:"init_cut_line"`
	CutLineStep     int32  `json:"cut_line_step"`
	FinalsHands     int32  `json:"finals_hands"` // 3 fixed hands
	ChampionBeans   int64  `json:"champion_beans"`
	ChampionTickets int64  `json:"champion_tickets"`
	ChampionMaster  int32  `json:"champion_master_pts"`
}

// JJCupContestant represents one participant in the Sit & Go bracket (flat JSON for Unity).
type JJCupContestant struct {
	PlayerID uint64 `json:"player_id"`
	Nickname string `json:"nickname"`
	IsHuman  bool   `json:"is_human"`
	Score    int32  `json:"score"`
	Alive    bool   `json:"alive"`
	Rank     int32  `json:"rank"`
}

// JJCupRun tracks a player's live JJ Sit & Go tournament bracket.
type JJCupRun struct {
	CupID           string            `json:"cup_id"`
	CupName         string            `json:"cup_name"`
	PlayerID        uint64            `json:"player_id"`
	Stage           string            `json:"stage"` // "prelim" | "finals" | "finished"
	StageLabel      string            `json:"stage_label"`
	PrelimRound     int32             `json:"prelim_round"`
	FinalsHand      int32             `json:"finals_hand"`
	FinalsTotal     int32             `json:"finals_total"`
	CurrentBase     int64             `json:"current_base"`
	CutLine         int32             `json:"cut_line"`
	PlayerScore     int32             `json:"player_score"`
	PlayerRank      int32             `json:"player_rank"`
	PlayerAlive     bool              `json:"player_alive"`
	CanContinue     bool              `json:"can_continue"`
	Finished        bool              `json:"finished"`
	RewardBeans     int64             `json:"reward_beans"`
	RewardTickets   int64             `json:"reward_tickets"`
	RewardMasterPts int32             `json:"reward_master_pts"`
	Standings       []JJCupContestant `json:"standings"`
	UpdatedAtUnixMs int64             `json:"updated_at_unix_ms"`
}

// JJCupChampion records JJ Cup winners in the Hall of Fame.
type JJCupChampion struct {
	CupID          string `json:"cup_id"`
	CupName        string `json:"cup_name"`
	WinnerID       uint64 `json:"winner_id"`
	WinnerNickname string `json:"winner_nickname"`
	FinalScore     int32  `json:"final_score"`
	RewardBeans    int64  `json:"reward_beans"`
	RewardTickets  int64  `json:"reward_tickets"`
	WonAtUnixMs    int64  `json:"won_at_unix_ms"`
}

// JJCupRoundOutcome is returned to settleRoundLocked to populate RoundSettleNotify.
type JJCupRoundOutcome struct {
	CupID           string
	StageLabel      string
	Score           int32
	Rank            int32
	Alive           bool
	CutLine         int32
	CanContinue     bool
	Finished        bool
	RewardBeans     int64
	RewardTickets   int64
	RewardMasterPts int32
}

func DefaultJJCups() []JJCupDef {
	return []JJCupDef{
		{
			ID:              "jj_6p_blitz",
			Name:            "JJ · 6人打立出局速赛",
			Subtitle:        "满人即开(0等待) · 初赛打立出局(底分递增+淘汰线) → 3强定局3副决冠 · 0豆免费参赛",
			EntryFee:        0,
			TotalPlayers:    6,
			InitScore:       1000,
			InitBaseScore:   100,
			InitCutLine:     650,
			CutLineStep:     150,
			FinalsHands:     3,
			ChampionBeans:   3600,
			ChampionTickets: 60,
			ChampionMaster:  100,
		},
		{
			ID:              "jj_9p_grand",
			Name:            "JJ · 9人仙门定局公开赛",
			Subtitle:        "9人打立出局(严苛淘汰线) → 3强定局3副轮庄决胜 · 300豆报名 · 夺冠8800豆+140奖券+200大师分",
			EntryFee:        300,
			TotalPlayers:    9,
			InitScore:       1000,
			InitBaseScore:   150,
			InitCutLine:     700,
			CutLineStep:     160,
			FinalsHands:     3,
			ChampionBeans:   8800,
			ChampionTickets: 140,
			ChampionMaster:  200,
		},
	}
}

func FindJJCupByID(id string) (JJCupDef, bool) {
	for _, d := range DefaultJJCups() {
		if d.ID == id {
			return d, true
		}
	}
	return JJCupDef{}, false
}

func (m *Manager) ListJJCups() []JJCupDef {
	return DefaultJJCups()
}

func (m *Manager) ListJJCupChampions() []JJCupChampion {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]JJCupChampion, len(m.jjChamps))
	copy(out, m.jjChamps)
	return out
}

func (m *Manager) GetActiveJJCupRun(playerID uint64) *JJCupRun {
	if playerID == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.jjRuns[playerID]
	if !ok || r == nil {
		return nil
	}
	cp := *r
	cp.Standings = append([]JJCupContestant(nil), r.Standings...)
	return &cp
}

var jjAiNames = []string{
	"玄机真人", "青莲剑客", "云鹤道长", "灵霄散人",
	"紫竹居士", "太华仙姑", "玉清长老", "沧溟道尊",
}

func sortJJCupStandings(list []JJCupContestant) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Alive != list[j].Alive {
			return list[i].Alive
		}
		return list[i].Score > list[j].Score
	})
	for i := range list {
		list[i].Rank = int32(i + 1)
	}
}

// JoinJJCup launches an instant Sit & Go JJ tournament for playerID (or resumes an active run)
// and allocates its ready-to-play 3-seat table (with AI bracket opponents auto-seated so it starts immediately!).
func (m *Manager) JoinJJCup(ctx context.Context, playerID uint64, nickname string, cupID string) (uint64, string, JJCupDef, *JJCupRun, error) {
	if playerID == 0 {
		return 0, "", JJCupDef{}, nil, errors.New("player_id is required")
	}
	def, ok := FindJJCupByID(cupID)
	if !ok {
		return 0, "", JJCupDef{}, nil, errors.New("jj cup not found")
	}

	if def.EntryFee > 0 {
		beans, err := m.bridge.LoadBeans(ctx, playerID)
		if err != nil {
			return 0, "", JJCupDef{}, nil, err
		}
		if beans < def.EntryFee {
			return 0, "", JJCupDef{}, nil, fmt.Errorf("欢乐豆不足（报名需 %d 豆）", def.EntryFee)
		}
		key := fmt.Sprintf("jjcup:entry:%s:p%d:%d", def.ID, playerID, time.Now().UnixNano())
		_, _ = m.bridge.CommitSettlement(ctx, platform.SettlementCommit{
			IdempotencyKey: key,
			PlayerID:       playerID,
			DeltaBeans:     -def.EntryFee,
			FinalBeans:     beans - def.EntryFee,
			Reason:         "doudizhu_jj_cup_entry",
		})
	}

	if nickname == "" {
		nickname = m.st.GetPlayer(playerID).Nickname
		if nickname == "" {
			nickname = fmt.Sprintf("道友%d", playerID%10000)
		}
	}

	standings := make([]JJCupContestant, 0, def.TotalPlayers)
	standings = append(standings, JJCupContestant{
		PlayerID: playerID, Nickname: nickname, IsHuman: true, Score: def.InitScore, Alive: true, Rank: 1,
	})
	for i := int32(1); i < def.TotalPlayers; i++ {
		standings = append(standings, JJCupContestant{
			PlayerID: 850000 + uint64(i),
			Nickname: jjAiNames[int(i-1)%len(jjAiNames)],
			IsHuman:  false,
			Score:    def.InitScore,
			Alive:    true,
			Rank:     i + 1,
		})
	}

	run := &JJCupRun{
		CupID:           def.ID,
		CupName:         def.Name,
		PlayerID:        playerID,
		Stage:           "prelim",
		StageLabel:      "JJ打立出局 · 第1轮",
		PrelimRound:     1,
		FinalsHand:      0,
		FinalsTotal:     def.FinalsHands,
		CurrentBase:     def.InitBaseScore,
		CutLine:         def.InitCutLine,
		PlayerScore:     def.InitScore,
		PlayerRank:      1,
		PlayerAlive:     true,
		CanContinue:     true,
		Finished:        false,
		Standings:       standings,
		UpdatedAtUnixMs: time.Now().UnixMilli(),
	}

	m.mu.Lock()
	m.jjRuns[playerID] = run
	tbl := m.allocateJJCupTableLocked(run, def)
	ticket := m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute)
	cp := *run
	cp.Standings = append([]JJCupContestant(nil), run.Standings...)
	m.mu.Unlock()

	return tbl.ID, ticket, def, &cp, nil
}

// NextJJCupHand allocates the next prelim or finals hand table for an active JJ Cup run.
func (m *Manager) NextJJCupHand(playerID uint64) (uint64, string, JJCupDef, *JJCupRun, error) {
	if playerID == 0 {
		return 0, "", JJCupDef{}, nil, errors.New("player_id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	run, ok := m.jjRuns[playerID]
	if !ok || run == nil || run.Finished || !run.CanContinue || !run.PlayerAlive {
		return 0, "", JJCupDef{}, nil, errors.New("当前没有可继续的 JJ 打立出局赛")
	}
	def, ok := FindJJCupByID(run.CupID)
	if !ok {
		return 0, "", JJCupDef{}, nil, errors.New("jj cup config missing")
	}
	tbl := m.allocateJJCupTableLocked(run, def)
	ticket := m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute)
	cp := *run
	cp.Standings = append([]JJCupContestant(nil), run.Standings...)
	return tbl.ID, ticket, def, &cp, nil
}

func (m *Manager) allocateJJCupTableLocked(run *JJCupRun, def JJCupDef) *Table {
	// Detach player from any previous settled table so EnterTable cleanly seats them in the fresh hand.
	delete(m.playerTable, run.PlayerID)

	tbl := m.newTableLocked(pb.RoomMode_ROOM_MODE_TOURNAMENT, 0, run.CurrentBase, "")
	tbl.JJCupID = def.ID
	tbl.JJCupStageLabel = run.StageLabel
	tbl.JJCupCutLine = run.CutLine
	tbl.JJCupScore = run.PlayerScore
	tbl.MaxMultiplier = 256
	if run.Stage == "finals" && run.FinalsHand > 0 {
		// Fair rotating FirstBidSeat across the 3 fixed finals hands: Hand 1->Seat 0, Hand 2->Seat 1, Hand 3->Seat 2!
		tbl.FixedFirstBidSeat = (run.FinalsHand - 1) % 3
	} else {
		tbl.FixedFirstBidSeat = -1
	}

	// Pre-seat 2 live bracket AI rivals on Seats 1 & 2 (Seat 0 reserved for human so EnterTable immediately deals!)
	botChars := []struct{ charID, costume string }{
		{"taohua", "daotong_base"},
		{"hulu", "daotong_base"},
	}
	picked := 0
	for _, c := range run.Standings {
		if c.IsHuman || !c.Alive {
			continue
		}
		if picked >= 2 {
			break
		}
		seatIdx := int32(picked + 1)
		tbl.Seats[seatIdx] = &Seat{
			Index:       seatIdx,
			PlayerID:    c.PlayerID,
			Nickname:    c.Nickname,
			CharacterID: botChars[picked].charID,
			CostumeID:   botChars[picked].costume,
			Beans:       int64(c.Score),
			Ready:       true,
			Online:      true,
			IsBot:       true,
			BidScore:    -1,
		}
		picked++
	}
	return tbl
}

// handleJJCupRoundEnd settles one JJ Sit & Go hand (prelim cut-line elimination OR finals 3-hand fixed scoring).
func (m *Manager) handleJJCupRoundEnd(ctx context.Context, tableID uint64, roundNo uint32, cupID string, playerID uint64, nickname string, deltaPoints int64) JJCupRoundOutcome {
	def, ok := FindJJCupByID(cupID)
	if !ok {
		return JJCupRoundOutcome{}
	}
	m.mu.Lock()
	run, exists := m.jjRuns[playerID]
	if !exists || run == nil || run.Finished {
		m.mu.Unlock()
		return JJCupRoundOutcome{}
	}

	// Clamp single-hand tournament score swing so cut-line battles stay tactical and competitive.
	clamped := int32(deltaPoints)
	if clamped > 900 {
		clamped = 900
	} else if clamped < -900 {
		clamped = -900
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(tableID)))

	// Update human & simulate concurrent bracket tables fairly.
	for i := range run.Standings {
		c := &run.Standings[i]
		if !c.Alive {
			continue
		}
		if c.IsHuman {
			c.Score += clamped
			if c.Score < 0 {
				c.Score = 0
			}
		} else {
			// Concurrent AI table zero-sum-like variance scaled to current stake
			swing := int32((rng.Intn(7) - 3) * int(run.CurrentBase/2))
			c.Score += swing
			if c.Score < 0 {
				c.Score = 0
			}
		}
	}

	if run.Stage == "prelim" {
		// Apply JJ "打立出局" cut-line elimination!
		for i := range run.Standings {
			if run.Standings[i].Alive && run.Standings[i].Score < run.CutLine {
				run.Standings[i].Alive = false
			}
		}
		sortJJCupStandings(run.Standings)

		// Find human status
		var human *JJCupContestant
		aliveCount := 0
		for i := range run.Standings {
			if run.Standings[i].Alive {
				aliveCount++
			}
			if run.Standings[i].IsHuman {
				human = &run.Standings[i]
			}
		}
		// Guarantee at least 3 alive if human survived and bots over-eliminated
		if human != nil && human.Alive && aliveCount < 3 {
			for i := range run.Standings {
				if !run.Standings[i].Alive {
					run.Standings[i].Alive = true
					aliveCount++
					if aliveCount >= 3 {
						break
					}
				}
			}
			sortJJCupStandings(run.Standings)
			for i := range run.Standings {
				if run.Standings[i].IsHuman {
					human = &run.Standings[i]
				}
			}
		}

		if human == nil || !human.Alive {
			// Eliminated in Prelim!
			run.Stage = "finished"
			run.Finished = true
			run.CanContinue = false
			run.PlayerAlive = false
			if human != nil {
				run.PlayerScore = human.Score
				run.PlayerRank = human.Rank
			}
			run.StageLabel = fmt.Sprintf("初赛打立出局 · 第%d名", run.PlayerRank)
			run.UpdatedAtUnixMs = time.Now().UnixMilli()
			out := buildJJCupOutcome(run)
			m.mu.Unlock()
			return out
		}

		run.PlayerScore = human.Score
		run.PlayerRank = human.Rank
		run.PlayerAlive = true

		// Advance to Finals once <= 3 survive OR after Prelim Round 2 (Top 3 cut to Finals)!
		if aliveCount <= 3 || run.PrelimRound >= 2 {
			// Keep Top 3 alive into Fixed 3-Hand Finals!
			for i := range run.Standings {
				if i < 3 {
					run.Standings[i].Alive = true
					// JJ Finals carry-over: 50% of prelim score + 1000 finals base!
					run.Standings[i].Score = 1000 + run.Standings[i].Score/2
				} else {
					run.Standings[i].Alive = false
				}
			}
			sortJJCupStandings(run.Standings)
			for i := range run.Standings {
				if run.Standings[i].IsHuman {
					human = &run.Standings[i]
				}
			}
			if !human.Alive {
				// Ranked 4th+ at prelim cutoff -> eliminated cleanly
				run.Stage = "finished"
				run.Finished = true
				run.CanContinue = false
				run.PlayerAlive = false
				run.PlayerScore = human.Score
				run.PlayerRank = human.Rank
				run.StageLabel = fmt.Sprintf("止步初赛 · 第%d名", run.PlayerRank)
				run.UpdatedAtUnixMs = time.Now().UnixMilli()
				out := buildJJCupOutcome(run)
				m.mu.Unlock()
				return out
			}
			run.Stage = "finals"
			run.FinalsHand = 1
			run.CurrentBase = def.InitBaseScore * 3
			run.CutLine = 0
			run.PlayerScore = human.Score
			run.PlayerRank = human.Rank
			run.StageLabel = fmt.Sprintf("JJ定局决赛 (1/%d)", def.FinalsHands)
			run.CanContinue = true
		} else {
			run.PrelimRound++
			run.CurrentBase = def.InitBaseScore * int64(run.PrelimRound)
			run.CutLine = def.InitCutLine + def.CutLineStep*(run.PrelimRound-1)
			run.StageLabel = fmt.Sprintf("JJ打立出局 · 第%d轮", run.PrelimRound)
			run.CanContinue = true
		}
		run.UpdatedAtUnixMs = time.Now().UnixMilli()
		out := buildJJCupOutcome(run)
		m.mu.Unlock()
		return out
	}

	// Finals stage: Fixed 3-hand cumulative scoring!
	sortJJCupStandings(run.Standings)
	var human *JJCupContestant
	for i := range run.Standings {
		if run.Standings[i].IsHuman {
			human = &run.Standings[i]
		}
	}
	if human != nil {
		run.PlayerScore = human.Score
		run.PlayerRank = human.Rank
	}

	if run.FinalsHand < def.FinalsHands {
		run.FinalsHand++
		run.StageLabel = fmt.Sprintf("JJ定局决赛 (%d/%d)", run.FinalsHand, def.FinalsHands)
		run.CanContinue = true
		run.UpdatedAtUnixMs = time.Now().UnixMilli()
		out := buildJJCupOutcome(run)
		m.mu.Unlock()
		return out
	}

	// Finals complete! Crown 1st / 2nd / 3rd and pay out Beans + Tickets + Master Points!
	run.Stage = "finished"
	run.Finished = true
	run.CanContinue = false
	var rBeans, rTickets int64
	var rMaster int32
	switch run.PlayerRank {
	case 1:
		rBeans = def.ChampionBeans
		rTickets = def.ChampionTickets
		rMaster = def.ChampionMaster
		run.StageLabel = "JJ定局决赛 · 夺冠封尊！"
	case 2:
		rBeans = def.ChampionBeans * 40 / 100
		rTickets = def.ChampionTickets * 50 / 100
		rMaster = def.ChampionMaster * 50 / 100
		run.StageLabel = "JJ定局决赛 · 荣膺亚军！"
	default:
		rBeans = def.ChampionBeans * 20 / 100
		rTickets = def.ChampionTickets * 25 / 100
		rMaster = def.ChampionMaster * 25 / 100
		run.StageLabel = "JJ定局决赛 · 斩获季军！"
	}
	run.RewardBeans = rBeans
	run.RewardTickets = rTickets
	run.RewardMasterPts = rMaster
	run.UpdatedAtUnixMs = time.Now().UnixMilli()

	// Record #1 overall in JJ Cup Hall of Fame
	winner := run.Standings[0]
	m.jjChamps = append([]JJCupChampion{{
		CupID:          def.ID,
		CupName:        def.Name,
		WinnerID:       winner.PlayerID,
		WinnerNickname: winner.Nickname,
		FinalScore:     winner.Score,
		RewardBeans:    def.ChampionBeans,
		RewardTickets:  def.ChampionTickets,
		WonAtUnixMs:    time.Now().UnixMilli(),
	}}, m.jjChamps...)
	if len(m.jjChamps) > 20 {
		m.jjChamps = m.jjChamps[:20]
	}

	out := buildJJCupOutcome(run)
	m.mu.Unlock()

	if rBeans > 0 || rTickets > 0 || rMaster > 0 {
		m.payoutTournamentReward(ctx, tableID, roundNo, playerID, nickname, rBeans, rTickets, int(rMaster), run.PlayerRank == 1, "doudizhu_jj_cup_finals")
	}
	return out
}

func buildJJCupOutcome(r *JJCupRun) JJCupRoundOutcome {
	return JJCupRoundOutcome{
		CupID:           r.CupID,
		StageLabel:      r.StageLabel,
		Score:           r.PlayerScore,
		Rank:            r.PlayerRank,
		Alive:           r.PlayerAlive,
		CutLine:         r.CutLine,
		CanContinue:     r.CanContinue,
		Finished:        r.Finished,
		RewardBeans:     r.RewardBeans,
		RewardTickets:   r.RewardTickets,
		RewardMasterPts: r.RewardMasterPts,
	}
}
