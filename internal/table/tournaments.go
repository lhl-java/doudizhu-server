package table

import (
	"context"
	"errors"
	"fmt"
	"time"

	"doudizhu_server/internal/platform"
	"doudizhu_server/pb"
)

// TournamentDef describes a quick-start Huanle Doudizhu style tournament cup.
type TournamentDef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Subtitle      string `json:"subtitle"`
	Mode          string `json:"mode"`
	RequiredSeats int32  `json:"required_seats"`
	EntryFee      int64  `json:"entry_fee"`
	PrizeBeans    int64  `json:"prize_beans"`
	BaseScore     int64  `json:"base_score"`
	ActiveTables  int    `json:"active_tables"`
}

// TournamentChampion records recent tournament winners for the Lobby Hall of Fame.
type TournamentChampion struct {
	TournamentID   string `json:"tournament_id"`
	TournamentName string `json:"tournament_name"`
	WinnerID       uint64 `json:"winner_id"`
	WinnerNickname string `json:"winner_nickname"`
	PrizeBeans     int64  `json:"prize_beans"`
	WonAtUnixMs    int64  `json:"won_at_unix_ms"`
}

func DefaultTournaments() []TournamentDef {
	return []TournamentDef{
		{
			ID:            "tour_quick_free",
			Name:          "青云免费快速赛",
			Subtitle:      "3人经典 · 0豆报名 · 夺冠立奖3000豆",
			Mode:          "classic",
			RequiredSeats: 3,
			EntryFee:      0,
			PrizeBeans:    3000,
			BaseScore:     100,
		},
		{
			ID:            "tour_laizi_cup",
			Name:          "仙门天地癞子杯",
			Subtitle:      "3人天地双癞子 · 500豆报名 · 夺冠奖5000豆",
			Mode:          "tiandi_laizi",
			RequiredSeats: 3,
			EntryFee:      500,
			PrizeBeans:    5000,
			BaseScore:     400,
		},
		{
			ID:            "tour_2p_blitz",
			Name:          "二人极速闪电杯",
			Subtitle:      "2人极速让牌 · 300豆报名 · 夺冠奖2500豆",
			Mode:          "two_player",
			RequiredSeats: 2,
			EntryFee:      300,
			PrizeBeans:    2500,
			BaseScore:     300,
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

func (m *Manager) recordTournamentChampion(tournamentID string, winnerID uint64, winnerNick string, prize int64) {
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
		WonAtUnixMs:    time.Now().UnixMilli(),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tourneyChamps = append([]TournamentChampion{rec}, m.tourneyChamps...)
	if len(m.tourneyChamps) > 20 {
		m.tourneyChamps = m.tourneyChamps[:20]
	}
}

// JoinTournament deducts entry fee (if any) and seats the player into an open or newly created tournament table.
func (m *Manager) JoinTournament(ctx context.Context, playerID uint64, tournamentID string) (uint64, string, TournamentDef, error) {
	if playerID == 0 {
		return 0, "", TournamentDef{}, errors.New("player_id is required")
	}
	td, ok := FindTournamentByID(tournamentID)
	if !ok {
		return 0, "", TournamentDef{}, errors.New("tournament not found")
	}

	if td.EntryFee > 0 {
		beans, err := m.bridge.LoadBeans(ctx, playerID)
		if err != nil {
			return 0, "", td, err
		}
		if beans < td.EntryFee {
			return 0, "", td, fmt.Errorf("insufficient beans: need %d, have %d", td.EntryFee, beans)
		}
		finalBeans, err := m.bridge.CommitSettlement(ctx, platform.SettlementCommit{
			IdempotencyKey: fmt.Sprintf("tour-entry:%s:p%d:%d", td.ID, playerID, time.Now().UnixNano()),
			PlayerID:       playerID,
			DeltaBeans:     -td.EntryFee,
			FinalBeans:     beans - td.EntryFee,
			Reason:         "doudizhu_tournament_entry",
		})
		if err != nil {
			return 0, "", td, err
		}
		p := m.st.GetPlayer(playerID)
		m.st.SyncPlayerIdentity(playerID, p.Nickname, p.CharacterID, p.CostumeID, finalBeans)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, tbl := range m.tables {
		tbl.mu.Lock()
		canJoin := tbl.TournamentID == td.ID &&
			tbl.Phase == pb.TablePhase_PHASE_WAITING &&
			tbl.freeSeatLocked() >= 0
		tbl.mu.Unlock()
		if canJoin {
			return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute), td, nil
		}
	}

	mode := ParseRoomMode(td.Mode)
	tbl := m.newTableLocked(mode, 0, td.BaseScore, "")
	tbl.TournamentID = td.ID
	tbl.TournamentPrize = td.PrizeBeans
	return tbl.ID, m.bridge.IssueTicket(playerID, tbl.ID, 30*time.Minute), td, nil
}
