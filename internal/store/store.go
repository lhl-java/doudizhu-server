package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type PlayerRecord struct {
	PlayerID         uint64            `json:"player_id"`
	Nickname         string            `json:"nickname"`
	CharacterID      string            `json:"character_id"`
	CostumeID        string            `json:"costume_id"`
	Beans            int64             `json:"beans"`
	Games            int               `json:"games"`
	Wins             int               `json:"wins"`
	BombsPlayed      int               `json:"bombs_played"`
	RankPoints       int               `json:"rank_points"`
	RankTier         int               `json:"rank_tier"`
	RankTitle        string            `json:"rank_title"`
	WinStreak        int               `json:"win_streak"`
	BestStreak       int               `json:"best_streak"`
	SignInStreak     int               `json:"sign_in_streak"`
	LastSignInDate   string            `json:"last_sign_in_date,omitempty"`
	ReliefDate       string            `json:"relief_date,omitempty"`
	ReliefCount      int               `json:"relief_count"`
	OwnedCharacters       []string          `json:"owned_characters"`
	OwnedCostumes         []string          `json:"owned_costumes"`
	OwnedThemes           []string          `json:"owned_themes,omitempty"`
	EquippedTheme         string            `json:"equipped_theme,omitempty"`
	OwnedFrames           []string          `json:"owned_frames,omitempty"`
	EquippedFrame         string            `json:"equipped_frame,omitempty"`
	OwnedBubbles          []string          `json:"owned_bubbles,omitempty"`
	EquippedBubble        string            `json:"equipped_bubble,omitempty"`
	OwnedDlcs             []string          `json:"owned_dlcs,omitempty"`
	PermanentAdFree       bool              `json:"permanent_ad_free"`
	JourneyXP             int               `json:"journey_xp"`
	JourneyDeluxeUnlocked bool              `json:"journey_deluxe_unlocked"`
	JourneyClaimedFree    []int             `json:"journey_claimed_free,omitempty"`
	JourneyClaimedDeluxe  []int             `json:"journey_claimed_deluxe,omitempty"`
	VoluntaryAdClaimCount int               `json:"voluntary_ad_claim_count"`
	TournamentTickets     int64             `json:"tournament_tickets"`
	MasterPoints          int               `json:"master_points"`
	TournamentTitles      int               `json:"tournament_titles"`
	ClaimedTaskDates      map[string]string `json:"claimed_task_dates,omitempty"`
	ClaimedTaskIDs        []string          `json:"claimed_task_ids,omitempty"`
	ClearedPuzzles        []string          `json:"cleared_puzzles,omitempty"`
	DailyGamesDate        string            `json:"daily_games_date,omitempty"`
	DailyGames            int               `json:"daily_games"`
	DailyWins             int               `json:"daily_wins"`
	DailyBombs            int               `json:"daily_bombs"`
}

type ReplaySeatSummary struct {
	SeatIndex  int32  `json:"seat_index"`
	PlayerID   uint64 `json:"player_id"`
	Nickname   string `json:"nickname"`
	IsLandlord bool   `json:"is_landlord"`
	IsWinner   bool   `json:"is_winner"`
	DeltaBeans int64  `json:"delta_beans"`
	FinalBeans int64  `json:"final_beans"`
}

type ReplayAction struct {
	SeatIndex int32    `json:"seat_index"`
	Pass      bool     `json:"pass"`
	HandType  string   `json:"hand_type"`
	Cards     []uint32 `json:"cards,omitempty"`
}

type ReplayRecord struct {
	ID              string              `json:"id"`
	TableID         uint64              `json:"table_id"`
	RoundNo         uint32              `json:"round_no"`
	Mode            string              `json:"mode"`
	FinishedAtMs    int64               `json:"finished_at_ms"`
	LandlordWon     bool                `json:"landlord_won"`
	Spring          bool                `json:"spring"`
	AntiSpring      bool                `json:"anti_spring"`
	BombCount       int32               `json:"bomb_count"`
	RocketCount     int32               `json:"rocket_count"`
	BaseScore       int64               `json:"base_score"`
	FinalMultiplier int32               `json:"final_multiplier"`
	Seats           []ReplaySeatSummary `json:"seats"`
	Actions         []ReplayAction      `json:"actions"`
}

type ShopItem struct {
	ItemID           string `json:"item_id"`
	Kind             string `json:"kind"` // character / costume / theme / frame / bubble / perk / pass / dlc
	TargetID         string `json:"target_id"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	PriceBeans       int64  `json:"price_beans"`
	PriceTickets     int64  `json:"price_tickets"`
	PriceCents       int    `json:"price_cents"`
	PlatformScope    string `json:"platform_scope"` // all / minigame_mobile / pc_console
	ZeroStatCosmetic bool   `json:"zero_stat_cosmetic"`
	CombatBonus      int    `json:"combat_bonus"` // Hard invariant: MUST ALWAYS be 0 (Zero Pay-to-Win!)
	SharesInRoom     bool   `json:"shares_in_room"`
	Owned            bool   `json:"owned"`
}

// ValidateFairCatalog enforces the zero Pay-to-Win redline across every catalog item:
// ZeroStatCosmetic MUST be true and CombatBonus MUST be strictly 0.
func ValidateFairCatalog(items []ShopItem) error {
	for _, it := range items {
		if !it.ZeroStatCosmetic || it.CombatBonus != 0 {
			return fmt.Errorf("fair-monetization violation on item %q: zero_stat_cosmetic=%v combat_bonus=%d",
				it.ItemID, it.ZeroStatCosmetic, it.CombatBonus)
		}
	}
	return nil
}

type TaskItem struct {
	TaskID      string `json:"task_id"`
	Title       string `json:"title"`
	Progress    int    `json:"progress"`
	Target      int    `json:"target"`
	RewardBeans int64  `json:"reward_beans"`
	Claimed     bool   `json:"claimed"`
	CanClaim    bool   `json:"can_claim"`
}

type persistedSnapshot struct {
	Players map[uint64]*PlayerRecord `json:"players"`
	Replays []ReplayRecord           `json:"replays"`
}

// Store provides zero-dependency atomic JSON persistence for player profiles,
// beans, costumes, daily sign-in, tasks, puzzle progress, and match replays.
type Store struct {
	mu           sync.Mutex
	filePath     string
	defaultBeans int64
	players      map[uint64]*PlayerRecord
	replays      []ReplayRecord
}

var signInRewards = [7]int64{800, 1200, 1500, 2000, 2500, 3200, 5000}

var daoistRealms = []struct {
	MinPoints int
	Title     string
}{
	{0, "炼气境"},
	{80, "筑基境"},
	{200, "金丹境"},
	{380, "元婴境"},
	{600, "化神境"},
	{900, "炼虚境"},
	{1300, "渡劫境"},
	{1800, "大乘仙尊"},
}

func DaoistRealm(points int) (int, string) {
	tier := 0
	title := daoistRealms[0].Title
	for i, r := range daoistRealms {
		if points >= r.MinPoints {
			tier = i
			title = r.Title
		}
	}
	return tier, title
}

func DefaultShopCatalog() []ShopItem {
	return []ShopItem{
		{ItemID: "char_taohua", Kind: "character", TargetID: "taohua", Name: "桃花女修", Description: "仙姿清雅的桃花女修角色（0数值纯外观）", PriceBeans: 0, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "char_hulu", Kind: "character", TargetID: "hulu", Name: "葫芦长者", Description: "笑口常开的葫芦老道角色（0数值纯外观）", PriceBeans: 0, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "costume_spring", Kind: "costume", TargetID: "daotong_spring", Name: "桃花春衣", Description: "道童春日霓裳·含独立胜负姿势（0数值纯外观）", PriceBeans: 2000, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "costume_ink", Kind: "costume", TargetID: "daotong_ink", Name: "暮色墨衣", Description: "水墨道袍·含独立胜负姿势（0数值纯外观）", PriceBeans: 3500, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "costume_moon", Kind: "costume", TargetID: "daotong_moon", Name: "桂月金衣", Description: "中秋金桂道袍·含独立胜负姿势（0数值纯外观）", PriceBeans: 5000, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "costume_snow", Kind: "costume", TargetID: "daotong_snow", Name: "雪色白衣", Description: "踏雪寻梅道袍·含独立胜负姿势（0数值纯外观）", PriceBeans: 6500, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "costume_festival", Kind: "costume", TargetID: "daotong_festival", Name: "庆典红衣", Description: "春节招财道袍·含独立胜负姿势（0数值纯外观）", PriceBeans: 8800, PlatformScope: "all", ZeroStatCosmetic: true},
		// Multiplayer room-shared visual themes (0 stat bonus; 1 owner shares festive visual ambiance with whole table!)
		{ItemID: "theme_cny_fortune", Kind: "theme", TargetID: "theme_cny_fortune", Name: "新春招财道场主题", Description: "全桌视觉共享！一人装备全房同享新春招财牌桌与氛围（0数值）", PriceBeans: 4000, PriceCents: 600, PlatformScope: "all", ZeroStatCosmetic: true, SharesInRoom: true},
		{ItemID: "theme_peach_garden", Kind: "theme", TargetID: "theme_peach_garden", Name: "桃花仙苑牌桌主题", Description: "全桌视觉共享！一人装备全房同享清雅桃花牌桌（0数值）", PriceBeans: 3000, PriceCents: 600, PlatformScope: "all", ZeroStatCosmetic: true, SharesInRoom: true},
		// Pure cosmetic frames & chat bubbles
		{ItemID: "frame_cny_ingot", Kind: "frame", TargetID: "frame_cny_ingot", Name: "招财元宝头像框", Description: "春节金元宝道家头像框（0数值纯外观）", PriceBeans: 1800, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "frame_dao_lotus", Kind: "frame", TargetID: "frame_dao_lotus", Name: "青莲玉境头像框", Description: "清雅青莲玉环头像框（0数值纯外观）", PriceBeans: 1200, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "bubble_cny_red", Kind: "bubble", TargetID: "bubble_cny_red", Name: "红绸福韵聊天气泡", Description: "对局快捷发言红绸福字气泡（0数值纯外观）", PriceBeans: 1500, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "bubble_dao_jade", Kind: "bubble", TargetID: "bubble_dao_jade", Name: "紫气东来聊天气泡", Description: "对局快捷发言祥云玉气泡（0数值纯外观）", PriceBeans: 1000, PlatformScope: "all", ZeroStatCosmetic: true},
		// Tiered fair monetization perks (zero Pay-to-Win, zero FOMO)
		{ItemID: "perk_ad_free", Kind: "perk", TargetID: "perk_ad_free", Name: "永久免广告特权卡", Description: "一次性买断！小游戏/移动端直接跳过全部自愿激励视频直领奖励", PriceBeans: 0, PriceCents: 600, PlatformScope: "minigame_mobile", ZeroStatCosmetic: true},
		{ItemID: "pass_journey_deluxe", Kind: "pass", TargetID: "pass_journey_deluxe", Name: "道途游历通行证（永不过期）", Description: "永不赛季清零、绝不逼肝！随时打几局逐步解锁全套纯外观", PriceBeans: 0, PriceCents: 1200, PlatformScope: "all", ZeroStatCosmetic: true},
		{ItemID: "dlc_cny_fortune_pack", Kind: "dlc", TargetID: "dlc_cny_fortune_pack", Name: "新春招财典藏扩展包 (DLC)", Description: "PC/主机高性价比内容扩展：解锁庆典红衣+招财共享牌桌+元宝框+福韵气泡", PriceBeans: 0, PriceCents: 1800, PlatformScope: "pc_console", ZeroStatCosmetic: true, SharesInRoom: true},
	}
}

func Open(filePath string, defaultBeans int64) (*Store, error) {
	if defaultBeans <= 0 {
		defaultBeans = 10000
	}
	s := &Store{
		filePath:     filePath,
		defaultBeans: defaultBeans,
		players:      make(map[uint64]*PlayerRecord),
	}
	if filePath != "" {
		raw, err := os.ReadFile(filePath)
		if err == nil && len(raw) > 0 {
			var snap persistedSnapshot
			if err := json.Unmarshal(raw, &snap); err != nil {
				return nil, fmt.Errorf("corrupt state file %s: %w", filePath, err)
			}
			if snap.Players != nil {
				s.players = snap.Players
			}
			s.replays = snap.Replays
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return s, nil
}

func todayKey(now time.Time) string {
	return now.Format("2006-01-02")
}

func (s *Store) ensurePlayerLocked(playerID uint64, fallbackBeans int64) *PlayerRecord {
	p, ok := s.players[playerID]
	if !ok {
		b := fallbackBeans
		if b <= 0 {
			b = s.defaultBeans
		}
		p = &PlayerRecord{
			PlayerID:         playerID,
			Nickname:         fmt.Sprintf("道友%d", playerID%10000),
			CharacterID:      "daotong",
			CostumeID:        "daotong_base",
			Beans:            b,
			OwnedCharacters:  []string{"daotong", "taohua", "hulu"},
			OwnedCostumes:    []string{"daotong_base"},
			ClaimedTaskDates: make(map[string]string),
		}
		s.players[playerID] = p
	}
	if p.ClaimedTaskDates == nil {
		p.ClaimedTaskDates = make(map[string]string)
	}
	flatClaimed := make([]string, 0, len(p.ClaimedTaskDates))
	for tid := range p.ClaimedTaskDates {
		flatClaimed = append(flatClaimed, tid)
	}
	sort.Strings(flatClaimed)
	p.ClaimedTaskIDs = flatClaimed
	if len(p.OwnedCharacters) == 0 {
		p.OwnedCharacters = []string{"daotong", "taohua", "hulu"}
	}
	if len(p.OwnedCostumes) == 0 {
		p.OwnedCostumes = []string{"daotong_base"}
	}
	if len(p.OwnedThemes) == 0 {
		p.OwnedThemes = []string{"theme_jade"}
	}
	if p.EquippedTheme == "" {
		p.EquippedTheme = "theme_jade"
	}
	tier, title := DaoistRealm(p.RankPoints)
	p.RankTier = tier
	p.RankTitle = title
	return p
}

func (s *Store) resetDailyCountersLocked(p *PlayerRecord, now time.Time) {
	today := todayKey(now)
	if p.DailyGamesDate != today {
		p.DailyGamesDate = today
		p.DailyGames = 0
		p.DailyWins = 0
		p.DailyBombs = 0
	}
}

func (s *Store) persistLocked() error {
	if s.filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(persistedSnapshot{
		Players: s.players,
		Replays: s.replays,
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func (s *Store) GetPlayer(playerID uint64) PlayerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	s.resetDailyCountersLocked(p, time.Now())
	return clonePlayer(p)
}

func (s *Store) SyncPlayerIdentity(playerID uint64, nickname, characterID, costumeID string, beans int64) PlayerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, beans)
	if nickname != "" {
		p.Nickname = nickname
	}
	if characterID != "" && containsString(p.OwnedCharacters, characterID) {
		p.CharacterID = characterID
	}
	if costumeID != "" && containsString(p.OwnedCostumes, costumeID) {
		p.CostumeID = costumeID
	}
	if beans >= 0 {
		p.Beans = beans
	}
	_ = s.persistLocked()
	return clonePlayer(p)
}

func (s *Store) RecordRoundOutcome(playerID uint64, nickname string, won bool, bombsInRound int, finalBeans int64) (rankUp bool, newTitle string, rankPoints int, winStreak int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	p := s.ensurePlayerLocked(playerID, finalBeans)
	s.resetDailyCountersLocked(p, now)
	if nickname != "" {
		p.Nickname = nickname
	}
	oldTier := p.RankTier
	p.Games++
	p.DailyGames++
	if won {
		p.Wins++
		p.DailyWins++
		p.WinStreak++
		if p.WinStreak > p.BestStreak {
			p.BestStreak = p.WinStreak
		}
		streakBonus := (p.WinStreak - 1) * 10
		if streakBonus > 50 {
			streakBonus = 50
		}
		p.RankPoints += 30 + streakBonus + bombsInRound*10
	} else {
		p.WinStreak = 0
		p.RankPoints -= 15
		if p.RankPoints < 0 {
			p.RankPoints = 0
		}
	}
	if bombsInRound > 0 {
		p.BombsPlayed += bombsInRound
		p.DailyBombs += bombsInRound
	}
	// Evergreen Journey Pass XP: always accumulates, NEVER resets or expires!
	xpGain := 30 + bombsInRound*15
	if won {
		xpGain += 20
	}
	p.JourneyXP += xpGain
	newTier, title := DaoistRealm(p.RankPoints)
	p.RankTier = newTier
	p.RankTitle = title
	p.Beans = finalBeans
	_ = s.persistLocked()
	return newTier > oldTier, title, p.RankPoints, p.WinStreak
}

func (s *Store) ClaimSignIn(playerID uint64, now time.Time) (int, int64, PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	today := todayKey(now)
	if p.LastSignInDate == today {
		return p.SignInStreak, 0, clonePlayer(p), errors.New("今日礼豆已领取，随时再来畅玩")
	}
	// Non-punishing cumulative progress (never resets back to Day 1 if you skip days!)
	p.SignInStreak = (p.SignInStreak % 7) + 1
	reward := signInRewards[p.SignInStreak-1]
	p.LastSignInDate = today
	p.Beans += reward
	_ = s.persistLocked()
	return p.SignInStreak, reward, clonePlayer(p), nil
}

func (s *Store) ClaimRelief(playerID uint64, now time.Time) (int64, int, PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	if p.Beans >= 1000 {
		return 0, 0, clonePlayer(p), errors.New("欢乐豆充足（≥1000），暂无需领取道观救济金")
	}
	today := todayKey(now)
	if p.ReliefDate != today {
		p.ReliefDate = today
		p.ReliefCount = 0
	}
	if p.ReliefCount >= 3 {
		return 0, 0, clonePlayer(p), errors.New("今日 3 次道观救济金已领完")
	}
	const grant int64 = 2000
	p.ReliefCount++
	p.Beans += grant
	_ = s.persistLocked()
	return grant, 3 - p.ReliefCount, clonePlayer(p), nil
}

func (s *Store) ListTasks(playerID uint64, now time.Time) []TaskItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	s.resetDailyCountersLocked(p, now)
	today := todayKey(now)

	defs := []struct {
		id     string
		title  string
		prog   int
		target int
		reward int64
	}{
		{"daily_signin", "今日道观签到 1 次", boolToInt(p.LastSignInDate == today), 1, 500},
		{"daily_play_1", "完成 1 局多人斗地主", p.DailyGames, 1, 800},
		{"daily_win_1", "赢得 1 局多人斗地主", p.DailyWins, 1, 1500},
		{"daily_bomb_1", "本局打出炸弹或王炸", p.DailyBombs, 1, 1200},
	}

	out := make([]TaskItem, 0, len(defs))
	for _, d := range defs {
		claimed := p.ClaimedTaskDates[d.id] == today
		prog := d.prog
		if prog > d.target {
			prog = d.target
		}
		out = append(out, TaskItem{
			TaskID:      d.id,
			Title:       d.title,
			Progress:    prog,
			Target:      d.target,
			RewardBeans: d.reward,
			Claimed:     claimed,
			CanClaim:    !claimed && prog >= d.target,
		})
	}
	return out
}

func (s *Store) ClaimTask(playerID uint64, taskID string, now time.Time) (int64, PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	s.resetDailyCountersLocked(p, now)
	today := todayKey(now)
	if p.ClaimedTaskDates[taskID] == today {
		return 0, clonePlayer(p), errors.New("该任务今日已领取")
	}

	var prog, target int
	var reward int64
	switch taskID {
	case "daily_signin":
		prog, target, reward = boolToInt(p.LastSignInDate == today), 1, 500
	case "daily_play_1":
		prog, target, reward = p.DailyGames, 1, 800
	case "daily_win_1":
		prog, target, reward = p.DailyWins, 1, 1500
	case "daily_bomb_1":
		prog, target, reward = p.DailyBombs, 1, 1200
	default:
		return 0, clonePlayer(p), errors.New("未知任务 ID")
	}
	if prog < target {
		return 0, clonePlayer(p), errors.New("任务尚未完成")
	}

	p.ClaimedTaskDates[taskID] = today
	p.Beans += reward
	_ = s.persistLocked()
	return reward, clonePlayer(p), nil
}

func isShopItemOwnedLocked(p *PlayerRecord, it ShopItem) bool {
	switch it.Kind {
	case "character":
		return containsString(p.OwnedCharacters, it.TargetID)
	case "costume":
		return containsString(p.OwnedCostumes, it.TargetID)
	case "theme":
		return containsString(p.OwnedThemes, it.TargetID)
	case "frame":
		return containsString(p.OwnedFrames, it.TargetID)
	case "bubble":
		return containsString(p.OwnedBubbles, it.TargetID)
	case "perk":
		return it.TargetID == "perk_ad_free" && p.PermanentAdFree
	case "pass":
		return it.TargetID == "pass_journey_deluxe" && p.JourneyDeluxeUnlocked
	case "dlc":
		return containsString(p.OwnedDlcs, it.TargetID)
	default:
		return false
	}
}

func grantShopItemLocked(p *PlayerRecord, it ShopItem) {
	switch it.Kind {
	case "character":
		if !containsString(p.OwnedCharacters, it.TargetID) {
			p.OwnedCharacters = append(p.OwnedCharacters, it.TargetID)
		}
		p.CharacterID = it.TargetID
	case "costume":
		if !containsString(p.OwnedCostumes, it.TargetID) {
			p.OwnedCostumes = append(p.OwnedCostumes, it.TargetID)
		}
		p.CharacterID = "daotong"
		p.CostumeID = it.TargetID
	case "theme":
		if !containsString(p.OwnedThemes, it.TargetID) {
			p.OwnedThemes = append(p.OwnedThemes, it.TargetID)
		}
		p.EquippedTheme = it.TargetID
	case "frame":
		if !containsString(p.OwnedFrames, it.TargetID) {
			p.OwnedFrames = append(p.OwnedFrames, it.TargetID)
		}
		p.EquippedFrame = it.TargetID
	case "bubble":
		if !containsString(p.OwnedBubbles, it.TargetID) {
			p.OwnedBubbles = append(p.OwnedBubbles, it.TargetID)
		}
		p.EquippedBubble = it.TargetID
	case "perk":
		if it.TargetID == "perk_ad_free" {
			p.PermanentAdFree = true
		}
	case "pass":
		if it.TargetID == "pass_journey_deluxe" {
			p.JourneyDeluxeUnlocked = true
		}
	case "dlc":
		if !containsString(p.OwnedDlcs, it.TargetID) {
			p.OwnedDlcs = append(p.OwnedDlcs, it.TargetID)
		}
		// Spring Festival Fortune DLC unlocks the curated zero-stat cosmetic bundle together!
		if it.TargetID == "dlc_cny_fortune_pack" {
			for _, c := range []string{"daotong_festival"} {
				if !containsString(p.OwnedCostumes, c) {
					p.OwnedCostumes = append(p.OwnedCostumes, c)
				}
			}
			if !containsString(p.OwnedThemes, "theme_cny_fortune") {
				p.OwnedThemes = append(p.OwnedThemes, "theme_cny_fortune")
			}
			if !containsString(p.OwnedFrames, "frame_cny_ingot") {
				p.OwnedFrames = append(p.OwnedFrames, "frame_cny_ingot")
			}
			if !containsString(p.OwnedBubbles, "bubble_cny_red") {
				p.OwnedBubbles = append(p.OwnedBubbles, "bubble_cny_red")
			}
			p.CharacterID = "daotong"
			p.CostumeID = "daotong_festival"
			p.EquippedTheme = "theme_cny_fortune"
			p.EquippedFrame = "frame_cny_ingot"
			p.EquippedBubble = "bubble_cny_red"
		}
	}
}

func (s *Store) ListShop(playerID uint64) []ShopItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	items := DefaultShopCatalog()
	for i := range items {
		items[i].Owned = isShopItemOwnedLocked(p, items[i])
		if items[i].PriceBeans > 0 && items[i].PriceTickets == 0 {
			tk := items[i].PriceBeans / 40
			if tk < 20 {
				tk = 20
			}
			items[i].PriceTickets = tk
		}
	}
	return items
}

// RecordTournamentAward credits persistent Tournament Tickets (仙门奖券/福卡), Master Points (大师分),
// champion counter, and syncs final beans after a tournament cashout, elimination floor payout, or championship.
func (s *Store) RecordTournamentAward(playerID uint64, nickname string, finalBeans int64, addTickets int64, addMasterPoints int, isChampion bool) PlayerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, finalBeans)
	if nickname != "" {
		p.Nickname = nickname
	}
	if finalBeans >= 0 {
		p.Beans = finalBeans
	}
	if addTickets > 0 {
		p.TournamentTickets += addTickets
	}
	if addMasterPoints > 0 {
		p.MasterPoints += addMasterPoints
	}
	if isChampion {
		p.TournamentTitles++
	}
	_ = s.persistLocked()
	return clonePlayer(p)
}

// RedeemShopWithTickets lets players redeem zero-stat pure cosmetics & room themes for FREE using Tournament Tickets!
func (s *Store) RedeemShopWithTickets(playerID uint64, itemID string) (ShopItem, PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)

	var found *ShopItem
	for _, it := range DefaultShopCatalog() {
		if it.ItemID == itemID || it.TargetID == itemID {
			copyIt := it
			if copyIt.PriceBeans > 0 && copyIt.PriceTickets == 0 {
				tk := copyIt.PriceBeans / 40
				if tk < 20 {
					tk = 20
				}
				copyIt.PriceTickets = tk
			}
			found = &copyIt
			break
		}
	}
	if found == nil {
		return ShopItem{}, clonePlayer(p), errors.New("商品不存在")
	}
	if isShopItemOwnedLocked(p, *found) {
		found.Owned = true
		return *found, clonePlayer(p), errors.New("已拥有该外观")
	}
	if found.PriceTickets <= 0 {
		return *found, clonePlayer(p), errors.New("该商品不支持奖券兑换")
	}
	if p.TournamentTickets < found.PriceTickets {
		return *found, clonePlayer(p), fmt.Errorf("仙门奖券不足（需要 %d 券，当前 %d 券）", found.PriceTickets, p.TournamentTickets)
	}
	p.TournamentTickets -= found.PriceTickets
	grantShopItemLocked(p, *found)
	found.Owned = true
	_ = s.persistLocked()
	return *found, clonePlayer(p), nil
}

func (s *Store) BuyShopItem(playerID uint64, itemID string) (ShopItem, PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)

	var found *ShopItem
	for _, it := range DefaultShopCatalog() {
		if it.ItemID == itemID || it.TargetID == itemID {
			copyIt := it
			found = &copyIt
			break
		}
	}
	if found == nil {
		return ShopItem{}, clonePlayer(p), errors.New("商品不存在")
	}
	if isShopItemOwnedLocked(p, *found) {
		found.Owned = true
		return *found, clonePlayer(p), errors.New("已拥有该外观或特权")
	}
	if found.PriceBeans == 0 && found.PriceCents > 0 {
		return *found, clonePlayer(p), errors.New("请通过平台直购通道解锁该良心特权/DLC")
	}
	if p.Beans < found.PriceBeans {
		return *found, clonePlayer(p), fmt.Errorf("欢乐豆不足（需要 %d，当前 %d）", found.PriceBeans, p.Beans)
	}

	p.Beans -= found.PriceBeans
	grantShopItemLocked(p, *found)
	found.Owned = true
	_ = s.persistLocked()
	return *found, clonePlayer(p), nil
}

// UnlockPlatformProduct grants a transparent, zero-Pay-to-Win entitlement (Permanent Ad-Free Card,
// Evergreen Journey Pass Deluxe, DLC Expansion Pack, or direct-purchase pure cosmetic) after platform checkout.
func (s *Store) UnlockPlatformProduct(playerID uint64, productID, channel, receiptToken string) (ShopItem, PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	if receiptToken == "" {
		return ShopItem{}, clonePlayer(p), errors.New("missing platform receipt token")
	}
	var found *ShopItem
	for _, it := range DefaultShopCatalog() {
		if it.ItemID == productID || it.TargetID == productID {
			copyIt := it
			found = &copyIt
			break
		}
	}
	if found == nil {
		return ShopItem{}, clonePlayer(p), errors.New("商品不存在")
	}
	grantShopItemLocked(p, *found)
	found.Owned = true
	_ = s.persistLocked()
	return *found, clonePlayer(p), nil
}

// EquipCosmetic equips any owned pure-cosmetic item (character, costume, theme, frame, bubble).
func (s *Store) EquipCosmetic(playerID uint64, kind, targetID string) (PlayerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	switch kind {
	case "character":
		if !containsString(p.OwnedCharacters, targetID) {
			return clonePlayer(p), errors.New("尚未拥有该角色")
		}
		p.CharacterID = targetID
	case "costume":
		if !containsString(p.OwnedCostumes, targetID) {
			return clonePlayer(p), errors.New("尚未拥有该装扮")
		}
		p.CharacterID = "daotong"
		p.CostumeID = targetID
	case "theme":
		if !containsString(p.OwnedThemes, targetID) {
			return clonePlayer(p), errors.New("尚未拥有该牌桌主题")
		}
		p.EquippedTheme = targetID
	case "frame":
		if targetID != "" && !containsString(p.OwnedFrames, targetID) {
			return clonePlayer(p), errors.New("尚未拥有该头像框")
		}
		p.EquippedFrame = targetID
	case "bubble":
		if targetID != "" && !containsString(p.OwnedBubbles, targetID) {
			return clonePlayer(p), errors.New("尚未拥有该聊天气泡")
		}
		p.EquippedBubble = targetID
	default:
		return clonePlayer(p), errors.New("未知外观类别")
	}
	_ = s.persistLocked()
	return clonePlayer(p), nil
}

// ClaimVoluntaryRewardedBonus awards an optional +600 beans bonus when the player voluntarily
// watches a rewarded video ad — OR skips the ad instantly when the player owns PermanentAdFree!
func (s *Store) ClaimVoluntaryRewardedBonus(playerID uint64, placement string, adCompleted bool) (rewardBeans int64, skippedAd bool, prof PlayerRecord, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	if !p.PermanentAdFree && !adCompleted {
		return 0, false, clonePlayer(p), errors.New("请先主动观看自愿激励视频，或解锁永久免广告特权卡直接领取")
	}
	skippedAd = p.PermanentAdFree
	const bonus int64 = 600
	p.Beans += bonus
	p.VoluntaryAdClaimCount++
	_ = s.persistLocked()
	return bonus, skippedAd, clonePlayer(p), nil
}

func (s *Store) MarkPuzzleCleared(playerID uint64, puzzleID string, rewardBeans int64) (int64, PlayerRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)
	if containsString(p.ClearedPuzzles, puzzleID) {
		return 0, clonePlayer(p)
	}
	p.ClearedPuzzles = append(p.ClearedPuzzles, puzzleID)
	p.Beans += rewardBeans
	_ = s.persistLocked()
	return rewardBeans, clonePlayer(p)
}

func (s *Store) AppendReplay(rec ReplayRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replays = append(s.replays, rec)
	if len(s.replays) > 100 {
		s.replays = s.replays[len(s.replays)-100:]
	}
	_ = s.persistLocked()
}

func (s *Store) ListReplays(limit int) []ReplayRecord {
	if limit <= 0 {
		limit = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.replays)
	if n == 0 {
		return []ReplayRecord{}
	}
	if limit > n {
		limit = n
	}
	out := make([]ReplayRecord, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, s.replays[i])
	}
	return out
}

func (s *Store) Leaderboard(limit int) []PlayerRecord {
	if limit <= 0 {
		limit = 20
	}
	s.mu.Lock()
	out := make([]PlayerRecord, 0, len(s.players))
	for _, p := range s.players {
		out = append(out, clonePlayer(p))
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Beans != out[j].Beans {
			return out[i].Beans > out[j].Beans
		}
		return out[i].Wins > out[j].Wins
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func clonePlayer(p *PlayerRecord) PlayerRecord {
	cp := *p
	cp.OwnedCharacters = append([]string(nil), p.OwnedCharacters...)
	cp.OwnedCostumes = append([]string(nil), p.OwnedCostumes...)
	cp.OwnedThemes = append([]string(nil), p.OwnedThemes...)
	cp.OwnedFrames = append([]string(nil), p.OwnedFrames...)
	cp.OwnedBubbles = append([]string(nil), p.OwnedBubbles...)
	cp.OwnedDlcs = append([]string(nil), p.OwnedDlcs...)
	cp.JourneyClaimedFree = append([]int(nil), p.JourneyClaimedFree...)
	cp.JourneyClaimedDeluxe = append([]int(nil), p.JourneyClaimedDeluxe...)
	cp.ClearedPuzzles = append([]string(nil), p.ClearedPuzzles...)
	if p.ClaimedTaskDates != nil {
		cp.ClaimedTaskDates = make(map[string]string, len(p.ClaimedTaskDates))
		for k, v := range p.ClaimedTaskDates {
			cp.ClaimedTaskDates[k] = v
		}
	}
	return cp
}
