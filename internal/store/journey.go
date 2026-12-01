package store

import (
	"errors"
	"fmt"
)

// JourneyMilestone defines a single tier of the Evergreen Never-Expiring Journey Pass (游历通行证).
// Progress NEVER resets seasonally and NEVER expires; all unlocked items are 0-stat pure cosmetics or beans.
type JourneyMilestone struct {
	Tier             int    `json:"tier"`
	RequiredXP       int    `json:"required_xp"`
	FreeLabel        string `json:"free_label"`
	FreeRewardBeans  int64  `json:"free_reward_beans,omitempty"`
	FreeItemID       string `json:"free_item_id,omitempty"`
	DeluxeLabel      string `json:"deluxe_label"`
	DeluxeBeans      int64  `json:"deluxe_reward_beans,omitempty"`
	DeluxeItemID     string `json:"deluxe_item_id,omitempty"`
	Unlocked         bool   `json:"unlocked"`
	FreeClaimed      bool   `json:"free_claimed"`
	DeluxeClaimed    bool   `json:"deluxe_claimed"`
	CanClaimFree     bool   `json:"can_claim_free"`
	CanClaimDeluxe   bool   `json:"can_claim_deluxe"`
}

// JourneyPassState summarizes a player's permanent, never-expiring Journey Pass progress.
type JourneyPassState struct {
	PassID         string             `json:"pass_id"`
	Title          string             `json:"title"`
	NeverExpires   bool               `json:"never_expires"`
	ZeroPayToWin   bool               `json:"zero_pay_to_win"`
	XP             int                `json:"xp"`
	Level          int                `json:"level"`
	DeluxeUnlocked bool               `json:"deluxe_unlocked"`
	DeluxePriceFen int                `json:"deluxe_price_cents"`
	Milestones     []JourneyMilestone `json:"milestones"`
}

func DefaultJourneyMilestones() []JourneyMilestone {
	return []JourneyMilestone{
		{Tier: 1, RequiredXP: 50, FreeLabel: "+1000 欢乐豆", FreeRewardBeans: 1000, DeluxeLabel: "青莲玉境头像框 + 1500豆", DeluxeBeans: 1500, DeluxeItemID: "frame_dao_lotus"},
		{Tier: 2, RequiredXP: 150, FreeLabel: "+1500 欢乐豆", FreeRewardBeans: 1500, DeluxeLabel: "紫气东来聊天气泡 + 2000豆", DeluxeBeans: 2000, DeluxeItemID: "bubble_dao_jade"},
		{Tier: 3, RequiredXP: 300, FreeLabel: "青莲玉境头像框", FreeItemID: "frame_dao_lotus", DeluxeLabel: "桃花春衣道袍（含胜负动作）", DeluxeItemID: "costume_spring"},
		{Tier: 4, RequiredXP: 500, FreeLabel: "+2500 欢乐豆", FreeRewardBeans: 2500, DeluxeLabel: "桃花仙苑共享牌桌主题（全房同享）", DeluxeItemID: "theme_peach_garden"},
		{Tier: 5, RequiredXP: 750, FreeLabel: "紫气东来聊天气泡", FreeItemID: "bubble_dao_jade", DeluxeLabel: "招财元宝头像框 + 红绸福韵气泡", DeluxeBeans: 2500, DeluxeItemID: "frame_cny_ingot"},
		{Tier: 6, RequiredXP: 1000, FreeLabel: "+5000 欢乐豆（圆满礼）", FreeRewardBeans: 5000, DeluxeLabel: "新春招财共享牌桌主题 + 庆典红衣", DeluxeBeans: 3000, DeluxeItemID: "theme_cny_fortune"},
	}
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Store) GetJourneyPass(playerID uint64) JourneyPassState {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)

	defs := DefaultJourneyMilestones()
	level := 0
	for i := range defs {
		m := &defs[i]
		m.Unlocked = p.JourneyXP >= m.RequiredXP
		if m.Unlocked {
			level = m.Tier
		}
		m.FreeClaimed = containsInt(p.JourneyClaimedFree, m.Tier)
		m.DeluxeClaimed = containsInt(p.JourneyClaimedDeluxe, m.Tier)
		m.CanClaimFree = m.Unlocked && !m.FreeClaimed
		m.CanClaimDeluxe = m.Unlocked && p.JourneyDeluxeUnlocked && !m.DeluxeClaimed
	}
	return JourneyPassState{
		PassID:         "evergreen_dao_journey_v1",
		Title:          "道途游历通行证（永不过期 · 绝不清零）",
		NeverExpires:   true,
		ZeroPayToWin:   true,
		XP:             p.JourneyXP,
		Level:          level,
		DeluxeUnlocked: p.JourneyDeluxeUnlocked,
		DeluxePriceFen: 1200,
		Milestones:     defs,
	}
}

func (s *Store) ClaimJourneyMilestone(playerID uint64, tier int, track string) (rewardBeans int64, grantedItem string, state JourneyPassState, prof PlayerRecord, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.ensurePlayerLocked(playerID, s.defaultBeans)

	var found *JourneyMilestone
	for _, m := range DefaultJourneyMilestones() {
		if m.Tier == tier {
			cp := m
			found = &cp
			break
		}
	}
	if found == nil {
		return 0, "", JourneyPassState{}, clonePlayer(p), errors.New("游历里程碑不存在")
	}
	if p.JourneyXP < found.RequiredXP {
		return 0, "", JourneyPassState{}, clonePlayer(p), fmt.Errorf("游历经验不足（需要 %d XP，当前 %d XP）", found.RequiredXP, p.JourneyXP)
	}

	grantByID := func(itemID string) {
		if itemID == "" {
			return
		}
		for _, cat := range DefaultShopCatalog() {
			if cat.ItemID == itemID || cat.TargetID == itemID {
				grantShopItemLocked(p, cat)
				grantedItem = cat.Name
				return
			}
		}
	}

	switch track {
	case "free":
		if containsInt(p.JourneyClaimedFree, tier) {
			return 0, "", JourneyPassState{}, clonePlayer(p), errors.New("该阶免费奖励已领取")
		}
		p.JourneyClaimedFree = append(p.JourneyClaimedFree, tier)
		rewardBeans = found.FreeRewardBeans
		p.Beans += rewardBeans
		grantByID(found.FreeItemID)
	case "deluxe":
		if !p.JourneyDeluxeUnlocked {
			return 0, "", JourneyPassState{}, clonePlayer(p), errors.New("请先解锁永不过期游历通行证")
		}
		if containsInt(p.JourneyClaimedDeluxe, tier) {
			return 0, "", JourneyPassState{}, clonePlayer(p), errors.New("该阶典藏奖励已领取")
		}
		p.JourneyClaimedDeluxe = append(p.JourneyClaimedDeluxe, tier)
		rewardBeans = found.DeluxeBeans
		p.Beans += rewardBeans
		grantByID(found.DeluxeItemID)
		// Tier 6 deluxe also includes costume_festival & Tier 5 includes bubble_cny_red
		if tier == 5 {
			grantByID("bubble_cny_red")
		} else if tier == 6 {
			grantByID("costume_festival")
		}
	default:
		return 0, "", JourneyPassState{}, clonePlayer(p), errors.New("无效的通行证轨道（free / deluxe）")
	}

	_ = s.persistLocked()
	prof = clonePlayer(p)
	// Build updated state while still locked
	defs := DefaultJourneyMilestones()
	level := 0
	for i := range defs {
		m := &defs[i]
		m.Unlocked = p.JourneyXP >= m.RequiredXP
		if m.Unlocked {
			level = m.Tier
		}
		m.FreeClaimed = containsInt(p.JourneyClaimedFree, m.Tier)
		m.DeluxeClaimed = containsInt(p.JourneyClaimedDeluxe, m.Tier)
		m.CanClaimFree = m.Unlocked && !m.FreeClaimed
		m.CanClaimDeluxe = m.Unlocked && p.JourneyDeluxeUnlocked && !m.DeluxeClaimed
	}
	state = JourneyPassState{
		PassID:         "evergreen_dao_journey_v1",
		Title:          "道途游历通行证（永不过期 · 绝不清零）",
		NeverExpires:   true,
		ZeroPayToWin:   true,
		XP:             p.JourneyXP,
		Level:          level,
		DeluxeUnlocked: p.JourneyDeluxeUnlocked,
		DeluxePriceFen: 1200,
		Milestones:     defs,
	}
	return rewardBeans, grantedItem, state, prof, nil
}
