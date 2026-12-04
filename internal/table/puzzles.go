package table

import "doudizhu_server/internal/rules"

// PuzzleDef defines a curated Daoist endgame puzzle (20-Stage Daoist Endgame Tower / 道门残局塔).
// Seat 0 is the human player (Landlord, leads first); Seats 1 & 2 are AI Farmers.
// Rank encoding: 0=3, 1=4, 2=5, 3=6, 4=7, 5=8, 6=9, 7=10, 8=J, 9=Q, 10=K, 11=A, 12=2, 13=SmallJoker, 14=BigJoker.
type PuzzleDef struct {
	ID          string   `json:"puzzle_id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	TierName    string   `json:"tier_name"`  // 初窥门径 / 精妙破阵 / 宗师博弈 / 仙尊绝杀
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
		// ==================== 第一阶：初窥门径 (1~5) ====================
		{
			ID:          "puzzle_1",
			Title:       "第1关 · 青云初试",
			Description: "手握王炸与单2，巧用炸弹夺回牌权一举清手！",
			TierName:    "初窥门径",
			Difficulty:  1,
			RewardBeans: 500,
			BaseScore:   100,
			PlayerHand:  []uint32{rules.BigJoker, rules.SmallJoker, pCard(12, 0), pCard(0, 0), pCard(0, 1)},
			RightHand:   []uint32{pCard(11, 0), pCard(10, 0), pCard(9, 0)},
			LeftHand:    []uint32{pCard(12, 1), pCard(5, 0), pCard(5, 1)},
		},
		{
			ID:          "puzzle_2",
			Title:       "第2关 · 顺水推舟",
			Description: "长顺压阵、对A收官，步步紧逼不留余地。",
			TierName:    "初窥门径",
			Difficulty:  1,
			RewardBeans: 600,
			BaseScore:   150,
			PlayerHand:  []uint32{pCard(0, 0), pCard(1, 1), pCard(2, 2), pCard(3, 3), pCard(4, 0), pCard(11, 0), pCard(11, 1)},
			RightHand:   []uint32{pCard(10, 0), pCard(10, 1), pCard(6, 0)},
			LeftHand:    []uint32{pCard(9, 0), pCard(9, 1), pCard(8, 0)},
		},
		{
			ID:          "puzzle_3",
			Title:       "第3关 · 玉剑双连",
			Description: "三连对先声夺人，对2锁死反扑。",
			TierName:    "初窥门径",
			Difficulty:  2,
			RewardBeans: 800,
			BaseScore:   200,
			PlayerHand:  []uint32{pCard(3, 0), pCard(3, 1), pCard(4, 0), pCard(4, 1), pCard(5, 0), pCard(5, 1), pCard(12, 0), pCard(12, 1), pCard(1, 0)},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(7, 0), pCard(7, 1)},
			LeftHand:    []uint32{pCard(10, 0), pCard(10, 1), pCard(2, 0), pCard(2, 1)},
		},
		{
			ID:          "puzzle_4",
			Title:       "第4关 · 四海惊雷",
			Description: "三带一配四条炸弹，算准顺序反客为主。",
			TierName:    "初窥门径",
			Difficulty:  2,
			RewardBeans: 1000,
			BaseScore:   250,
			PlayerHand:  []uint32{pCard(6, 0), pCard(6, 1), pCard(6, 2), pCard(6, 3), pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(2, 0), pCard(10, 0)},
			RightHand:   []uint32{pCard(9, 0), pCard(9, 1), pCard(9, 2), pCard(12, 0), pCard(0, 0)},
			LeftHand:    []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(1, 0), pCard(3, 0)},
		},
		{
			ID:          "puzzle_5",
			Title:       "第5关 · 紫霄绝杀",
			Description: "飞机带双翅配合王炸，体验巅峰道法连招！",
			TierName:    "初窥门径",
			Difficulty:  2,
			RewardBeans: 1200,
			BaseScore:   300,
			PlayerHand:  []uint32{pCard(4, 0), pCard(4, 1), pCard(4, 2), pCard(5, 0), pCard(5, 1), pCard(5, 2), pCard(0, 0), pCard(1, 0), rules.SmallJoker, rules.BigJoker},
			RightHand:   []uint32{pCard(7, 0), pCard(7, 1), pCard(7, 2), pCard(7, 3), pCard(12, 0), pCard(12, 1)},
			LeftHand:    []uint32{pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(11, 0), pCard(9, 0)},
		},

		// ==================== 第二阶：精妙破阵 (6~10) ====================
		{
			ID:          "puzzle_6",
			Title:       "第6关 · 单骑闯关",
			Description: "单2与大王轮番卡点，让双农的大对子无从落地。",
			TierName:    "精妙破阵",
			Difficulty:  3,
			RewardBeans: 1400,
			BaseScore:   300,
			PlayerHand:  []uint32{rules.BigJoker, pCard(12, 0), pCard(10, 0), pCard(10, 1), pCard(4, 0), pCard(4, 1)},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(8, 0), pCard(8, 1)},
			LeftHand:    []uint32{rules.SmallJoker, pCard(9, 0), pCard(9, 1), pCard(5, 0)},
		},
		{
			ID:          "puzzle_7",
			Title:       "第7关 · 巧拆双顺",
			Description: "六张顺子拆还是连？抓住对手缺口一击必杀。",
			TierName:    "精妙破阵",
			Difficulty:  3,
			RewardBeans: 1500,
			BaseScore:   350,
			PlayerHand:  []uint32{pCard(2, 0), pCard(3, 0), pCard(4, 0), pCard(5, 0), pCard(6, 0), pCard(7, 0), pCard(12, 0), pCard(12, 1)},
			RightHand:   []uint32{pCard(3, 1), pCard(4, 1), pCard(5, 1), pCard(6, 1), pCard(7, 1), pCard(8, 1), pCard(11, 0)},
			LeftHand:    []uint32{pCard(10, 0), pCard(10, 1), pCard(9, 0), pCard(9, 1)},
		},
		{
			ID:          "puzzle_8",
			Title:       "第8关 · 三带二控尾",
			Description: "三张带对巧妙过掉孤张，用大王牢牢锁住最后一手。",
			TierName:    "精妙破阵",
			Difficulty:  3,
			RewardBeans: 1600,
			BaseScore:   350,
			PlayerHand:  []uint32{pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(2, 0), pCard(2, 1), rules.BigJoker, pCard(6, 0)},
			RightHand:   []uint32{pCard(7, 0), pCard(7, 1), pCard(7, 2), pCard(4, 0), pCard(4, 1), pCard(12, 0)},
			LeftHand:    []uint32{pCard(11, 0), pCard(11, 1), pCard(10, 0), pCard(10, 1), rules.SmallJoker},
		},
		{
			ID:          "puzzle_9",
			Title:       "第9关 · 声东击西",
			Description: "先逼出对手炸弹，再用隐藏四条回敬清台！",
			TierName:    "精妙破阵",
			Difficulty:  3,
			RewardBeans: 1800,
			BaseScore:   400,
			PlayerHand:  []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(11, 3), pCard(9, 0), pCard(9, 1), pCard(3, 0), pCard(3, 1)},
			RightHand:   []uint32{pCard(5, 0), pCard(5, 1), pCard(5, 2), pCard(5, 3), pCard(10, 0), pCard(10, 1)},
			LeftHand:    []uint32{pCard(12, 0), pCard(12, 1), pCard(7, 0), pCard(7, 1)},
		},
		{
			ID:          "puzzle_10",
			Title:       "第10关 · 四带二奇谋",
			Description: "四带二单并非浪费炸弹，关键时刻一步直通终点！",
			TierName:    "精妙破阵",
			Difficulty:  3,
			RewardBeans: 2000,
			BaseScore:   400,
			PlayerHand:  []uint32{pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(10, 3), pCard(0, 0), pCard(1, 0), pCard(12, 0), pCard(12, 1)},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(8, 0), pCard(8, 1), pCard(6, 0)},
			LeftHand:    []uint32{pCard(9, 0), pCard(9, 1), pCard(7, 0), pCard(7, 1), pCard(5, 0)},
		},

		// ==================== 第三阶：宗师博弈 (11~15) ====================
		{
			ID:          "puzzle_11",
			Title:       "第11关 · 连对封喉",
			Description: "四连对横扫千军，留小王单挑定胜负。",
			TierName:    "宗师博弈",
			Difficulty:  4,
			RewardBeans: 2200,
			BaseScore:   450,
			PlayerHand:  []uint32{pCard(5, 0), pCard(5, 1), pCard(6, 0), pCard(6, 1), pCard(7, 0), pCard(7, 1), pCard(8, 0), pCard(8, 1), rules.BigJoker, pCard(12, 0)},
			RightHand:   []uint32{pCard(4, 0), pCard(4, 1), pCard(9, 0), pCard(9, 1), pCard(10, 0), pCard(10, 1), pCard(11, 0)},
			LeftHand:    []uint32{rules.SmallJoker, pCard(12, 1), pCard(12, 2), pCard(2, 0), pCard(2, 1)},
		},
		{
			ID:          "puzzle_12",
			Title:       "第12关 · 破釜沉舟",
			Description: "两手小牌如何全逃？靠大炸与对2精准夺权。",
			TierName:    "宗师博弈",
			Difficulty:  4,
			RewardBeans: 2400,
			BaseScore:   500,
			PlayerHand:  []uint32{pCard(12, 0), pCard(12, 1), pCard(12, 2), pCard(12, 3), pCard(0, 0), pCard(1, 0), pCard(1, 1), pCard(11, 0), pCard(11, 1)},
			RightHand:   []uint32{pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(10, 3), pCard(9, 0), pCard(9, 1)},
			LeftHand:    []uint32{pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(7, 0), pCard(7, 1)},
		},
		{
			ID:          "puzzle_13",
			Title:       "第13关 · 过桥抽板",
			Description: "两段顺子首尾衔接，算清对手断张避免被反杀。",
			TierName:    "宗师博弈",
			Difficulty:  4,
			RewardBeans: 2600,
			BaseScore:   500,
			PlayerHand:  []uint32{pCard(0, 0), pCard(1, 0), pCard(2, 0), pCard(3, 0), pCard(4, 0), pCard(7, 0), pCard(8, 0), pCard(9, 0), pCard(10, 0), pCard(11, 0), rules.BigJoker},
			RightHand:   []uint32{pCard(2, 1), pCard(3, 1), pCard(4, 1), pCard(5, 1), pCard(6, 1), pCard(12, 0), pCard(12, 1)},
			LeftHand:    []uint32{pCard(6, 0), pCard(7, 1), pCard(8, 1), pCard(9, 1), pCard(10, 1), rules.SmallJoker},
		},
		{
			ID:          "puzzle_14",
			Title:       "第14关 · 双飞破月",
			Description: "三联飞机带三单，一回合甩掉 12 张惊艳全场！",
			TierName:    "宗师博弈",
			Difficulty:  4,
			RewardBeans: 2800,
			BaseScore:   550,
			PlayerHand:  []uint32{pCard(6, 0), pCard(6, 1), pCard(6, 2), pCard(7, 0), pCard(7, 1), pCard(7, 2), pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(0, 0), pCard(1, 0), pCard(2, 0), rules.BigJoker},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(12, 0), pCard(12, 1), pCard(4, 0)},
			LeftHand:    []uint32{pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(9, 0), pCard(9, 1), rules.SmallJoker},
		},
		{
			ID:          "puzzle_15",
			Title:       "第15关 · 绝地反击",
			Description: "面对双炸农民夹击，留住王炸与三条完成惊天逆转。",
			TierName:    "宗师博弈",
			Difficulty:  4,
			RewardBeans: 3000,
			BaseScore:   600,
			PlayerHand:  []uint32{rules.BigJoker, rules.SmallJoker, pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(5, 0), pCard(5, 1), pCard(12, 0)},
			RightHand:   []uint32{pCard(3, 0), pCard(3, 1), pCard(3, 2), pCard(3, 3), pCard(9, 0), pCard(9, 1)},
			LeftHand:    []uint32{pCard(7, 0), pCard(7, 1), pCard(7, 2), pCard(7, 3), pCard(10, 0), pCard(10, 1)},
		},

		// ==================== 第四阶：仙尊绝杀 (16~20) ====================
		{
			ID:          "puzzle_16",
			Title:       "第16关 · 借刀杀人",
			Description: "先放小对诱敌深入，再以炸弹 + 顺子双杀收官。",
			TierName:    "仙尊绝杀",
			Difficulty:  5,
			RewardBeans: 3200,
			BaseScore:   650,
			PlayerHand:  []uint32{pCard(9, 0), pCard(9, 1), pCard(9, 2), pCard(9, 3), pCard(3, 0), pCard(4, 0), pCard(5, 0), pCard(6, 0), pCard(7, 0), pCard(1, 0), pCard(1, 1)},
			RightHand:   []uint32{pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(8, 3), pCard(12, 0), pCard(12, 1)},
			LeftHand:    []uint32{pCard(11, 0), pCard(11, 1), pCard(10, 0), pCard(10, 1), pCard(2, 0), pCard(2, 1)},
		},
		{
			ID:          "puzzle_17",
			Title:       "第17关 · 天雷双炸",
			Description: "手握双炸与对2，精确算清对手回手牌一口气打穿。",
			TierName:    "仙尊绝杀",
			Difficulty:  5,
			RewardBeans: 3500,
			BaseScore:   700,
			PlayerHand:  []uint32{pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(8, 3), pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(10, 3), pCard(12, 0), pCard(12, 1), pCard(0, 0), pCard(3, 0)},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(11, 3), pCard(9, 0), pCard(9, 1)},
			LeftHand:    []uint32{rules.BigJoker, rules.SmallJoker, pCard(6, 0), pCard(6, 1), pCard(5, 0)},
		},
		{
			ID:          "puzzle_18",
			Title:       "第18关 · 飞机带双对",
			Description: "10张飞机带两对起手压制，残局大王单骑绝杀。",
			TierName:    "仙尊绝杀",
			Difficulty:  5,
			RewardBeans: 3800,
			BaseScore:   750,
			PlayerHand:  []uint32{pCard(9, 0), pCard(9, 1), pCard(9, 2), pCard(10, 0), pCard(10, 1), pCard(10, 2), pCard(2, 0), pCard(2, 1), pCard(3, 0), pCard(3, 1), rules.BigJoker, pCard(12, 0)},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(7, 0), pCard(7, 1), pCard(12, 1)},
			LeftHand:    []uint32{pCard(8, 0), pCard(8, 1), pCard(8, 2), pCard(6, 0), pCard(6, 1), rules.SmallJoker},
		},
		{
			ID:          "puzzle_19",
			Title:       "第19关 · 九天玄顺",
			Description: "十张通天长顺配合炸弹，极致控场零失误通关。",
			TierName:    "仙尊绝杀",
			Difficulty:  5,
			RewardBeans: 4200,
			BaseScore:   800,
			PlayerHand:  []uint32{pCard(0, 0), pCard(1, 0), pCard(2, 0), pCard(3, 0), pCard(4, 0), pCard(5, 0), pCard(6, 0), pCard(7, 0), pCard(8, 0), pCard(9, 0), pCard(12, 0), pCard(12, 1), pCard(12, 2), pCard(12, 3)},
			RightHand:   []uint32{pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(11, 3), pCard(10, 0), pCard(10, 1)},
			LeftHand:    []uint32{rules.BigJoker, rules.SmallJoker, pCard(9, 1), pCard(9, 2), pCard(8, 1)},
		},
		{
			ID:          "puzzle_20",
			Title:       "第20关 · 道尊问鼎（终局）",
			Description: "道门残局塔最终试炼！王炸 + 炸弹 + 飞机组合破尽天下奇局。",
			TierName:    "仙尊绝杀",
			Difficulty:  5,
			RewardBeans: 5000,
			BaseScore:   1000,
			PlayerHand:  []uint32{rules.BigJoker, rules.SmallJoker, pCard(11, 0), pCard(11, 1), pCard(11, 2), pCard(11, 3), pCard(4, 0), pCard(4, 1), pCard(4, 2), pCard(5, 0), pCard(5, 1), pCard(5, 2), pCard(0, 0), pCard(1, 0)},
			RightHand:   []uint32{pCard(12, 0), pCard(12, 1), pCard(12, 2), pCard(12, 3), pCard(10, 0), pCard(10, 1), pCard(10, 2)},
			LeftHand:    []uint32{pCard(9, 0), pCard(9, 1), pCard(9, 2), pCard(9, 3), pCard(8, 0), pCard(8, 1), pCard(7, 0)},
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
