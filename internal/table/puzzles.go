package table

import "doudizhu_server/internal/rules"

// PuzzleDef defines a curated Daoist endgame puzzle (残局挑战).
// Seat 0 is the human player (Landlord, leads first); Seats 1 & 2 are AI Farmers.
type PuzzleDef struct {
	ID          string   `json:"puzzle_id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Difficulty  int      `json:"difficulty"` // 1..5
	RewardBeans int64    `json:"reward_beans"`
	BaseScore   int64    `json:"base_score"`
	PlayerHand  []uint32 `json:"-"`
	RightHand   []uint32 `json:"-"`
	LeftHand    []uint32 `json:"-"`
	Cleared     bool     `json:"cleared"`
}

func pCard(rank, suit int) uint32 {
	if rank == 13 {
		return rules.SmallJoker
	}
	if rank == 14 {
		return rules.BigJoker
	}
	return uint32(rank*4 + suit)
}

func DefaultPuzzles() []PuzzleDef {
	return []PuzzleDef{
		{
			ID:          "puzzle_1",
			Title:       "残局一 · 青云初试",
			Description: "手握王炸与单2，巧用炸弹夺回牌权一举清手！",
			Difficulty:  1,
			RewardBeans: 500,
			BaseScore:   100,
			// Player: BigJoker, SmallJoker, 2♠, 3♠, 3♥
			PlayerHand: []uint32{rules.BigJoker, rules.SmallJoker, pCard(12, 0), pCard(0, 0), pCard(0, 1)},
			// Right: A♠, K♠, Q♠
			RightHand: []uint32{pCard(11, 0), pCard(10, 0), pCard(9, 0)},
			// Left: 2♥, 8♠, 8♥
			LeftHand: []uint32{pCard(12, 1), pCard(5, 0), pCard(5, 1)},
		},
		{
			ID:          "puzzle_2",
			Title:       "残局二 · 顺水推舟",
			Description: "长顺压阵、对A收官，步步紧逼不留余地。",
			Difficulty:  2,
			RewardBeans: 800,
			BaseScore:   150,
			// Player: 3-4-5-6-7 + A♠ A♥
			PlayerHand: []uint32{pCard(0, 0), pCard(1, 1), pCard(2, 2), pCard(3, 3), pCard(4, 0), pCard(11, 0), pCard(11, 1)},
			// Right: K♠ K♥ 9♠
			RightHand: []uint32{pCard(10, 0), pCard(10, 1), pCard(6, 0)},
			// Left: Q♠ Q♥ J♠
			LeftHand: []uint32{pCard(9, 0), pCard(9, 1), pCard(8, 0)},
		},
		{
			ID:          "puzzle_3",
			Title:       "残局三 · 玉剑双连",
			Description: "三连对先声夺人，对2锁死反扑。",
			Difficulty:  3,
			RewardBeans: 1200,
			BaseScore:   200,
			// Player: 667788 + 2♠ 2♥ + 4♠
			PlayerHand: []uint32{pCard(3, 0), pCard(3, 1), pCard(4, 0), pCard(4, 1), pCard(5, 0), pCard(5, 1), pCard(12, 0), pCard(12, 1), pCard(1, 0)},
			// Right: A♠ A♥ 10♠ 10♥
			RightHand: []uint32{pCard(11, 0), pCard(11, 1), pCard(7, 0), pCard(7, 1)},
			// Left: K♠ K♥ 5♠ 5♥
			LeftHand: []uint32{pCard(10, 0), pCard(10, 1), pCard(2, 0), pCard(2, 1)},
		},
		{
			ID:          "puzzle_4",
			Title:       "残局四 · 四海惊雷",
			Description: "三带一配四条炸弹，算准顺序反客为主。",
			Difficulty:  4,
			RewardBeans: 1800,
			BaseScore:   300,
			// Player: 9999 + JJJ + 5♠ + K♠
			PlayerHand: []uint32{pCard(6, 0), pCard(6, 1), pCard(6, 2), pCard(6, 3), pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(2, 0), pCard(10, 0)},
			// Right: QQQ + 2♠ + 3♠
			RightHand: []uint32{pCard(9, 0), pCard(9, 1), pCard(9, 2), pCard(12, 0), pCard(0, 0)},
			// Left: AAA + 4♠ + 6♠
			LeftHand: []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(1, 0), pCard(3, 0)},
		},
		{
			ID:          "puzzle_5",
			Title:       "残局五 · 紫霄绝杀",
			Description: "飞机带双翅配合王炸，体验巅峰道法连招！",
			Difficulty:  5,
			RewardBeans: 3000,
			BaseScore:   500,
			// Player: 777888 + 3♠ + 4♠ + SmallJoker + BigJoker
			PlayerHand: []uint32{pCard(4, 0), pCard(4, 1), pCard(4, 2), pCard(5, 0), pCard(5, 1), pCard(5, 2), pCard(0, 0), pCard(1, 0), rules.SmallJoker, rules.BigJoker},
			// Right: 10-10-10-10 + 2♠ + 2♥
			RightHand: []uint32{pCard(7, 0), pCard(7, 1), pCard(7, 2), pCard(7, 3), pCard(12, 0), pCard(12, 1)},
			// Left: KKK + A♠ + Q♠
			LeftHand: []uint32{pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(11, 0), pCard(9, 0)},
		},
	}
}

func FindPuzzleByID(id string) (PuzzleDef, bool) {
	for _, p := range DefaultPuzzles() {
		if p.ID == id {
			return p, true
		}
	}
	return PuzzleDef{}, false
}
