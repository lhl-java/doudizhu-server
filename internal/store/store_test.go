package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStorePersistenceSignInTasksShopAndReplays(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "ddz_state.json")

	s, err := Open(stateFile, 5000)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	// 1. Daily Sign-In
	streak, reward, prof, err := s.ClaimSignIn(1001, now)
	if err != nil || streak != 1 || reward != 800 || prof.Beans != 5800 {
		t.Fatalf("sign-in failed: streak=%d reward=%d beans=%d err=%v", streak, reward, prof.Beans, err)
	}
	if _, _, _, err := s.ClaimSignIn(1001, now); err == nil {
		t.Fatal("duplicate sign-in on same day must fail")
	}

	// 2. Claim sign-in task
	tReward, prof, err := s.ClaimTask(1001, "daily_signin", now)
	if err != nil || tReward != 500 || prof.Beans != 6300 {
		t.Fatalf("claim task failed: reward=%d beans=%d err=%v", tReward, prof.Beans, err)
	}

	// 3. Buy Daoist costume from shop
	item, prof, err := s.BuyShopItem(1001, "costume_spring")
	if err != nil || !item.Owned || prof.Beans != 4300 || prof.CostumeID != "daotong_spring" {
		t.Fatalf("buy shop item failed: item=%+v prof=%+v err=%v", item, prof, err)
	}
	if _, _, err := s.BuyShopItem(1001, "costume_spring"); err == nil {
		t.Fatal("re-buying already owned costume must fail")
	}

	// 4. Relief beans when low
	s.RecordRoundOutcome(1001, "清风道友", false, 1, 200)
	grant, remLeft, prof, err := s.ClaimRelief(1001, now)
	if err != nil || grant != 2000 || remLeft != 2 || prof.Beans != 2200 {
		t.Fatalf("relief failed: grant=%d left=%d beans=%d err=%v", grant, remLeft, prof.Beans, err)
	}

	// 5. Append replay & reload store from disk to verify durability
	s.AppendReplay(ReplayRecord{
		ID: "r1", TableID: 10001, RoundNo: 1, Mode: "ROOM_MODE_CLASSIC",
		LandlordWon: true, FinalMultiplier: 4, BaseScore: 100,
	})

	reloaded, err := Open(stateFile, 5000)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	p2 := reloaded.GetPlayer(1001)
	if p2.Beans != 2200 || p2.CostumeID != "daotong_spring" || p2.SignInStreak != 1 {
		t.Fatalf("reloaded player mismatch: %+v", p2)
	}
	replays := reloaded.ListReplays(10)
	if len(replays) != 1 || replays[0].ID != "r1" {
		t.Fatalf("reloaded replays mismatch: %+v", replays)
	}
}

func TestFairMonetizationEvergreenPassAdFreeAndNonPunishingSignIn(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "fair_state.json")
	s, err := Open(stateFile, 8000)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// 1. Non-punishing cumulative check-in: skipping 20 days does NOT reset progress back to 1!
	day1 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	day21 := day1.AddDate(0, 0, 20)
	st1, _, _, err := s.ClaimSignIn(2001, day1)
	if err != nil || st1 != 1 {
		t.Fatalf("day1 sign-in: st=%d err=%v", st1, err)
	}
	st2, _, _, err := s.ClaimSignIn(2001, day21)
	if err != nil || st2 != 2 {
		t.Fatalf("skipping 20 days must NOT punish/reset sign-in progress, expected 2 got %d (err=%v)", st2, err)
	}

	// 2. Evergreen Journey Pass accumulates XP from normal play and NEVER expires
	s.RecordRoundOutcome(2001, "自在道友", true, 2, 9500) // +30 +20 +30 = 80 XP -> reaches Tier 1 (50 XP)!
	jp := s.GetJourneyPass(2001)
	if !jp.NeverExpires || !jp.ZeroPayToWin || jp.XP != 80 || jp.Level != 1 {
		t.Fatalf("unexpected journey pass state: %+v", jp)
	}
	fb, _, jp2, _, err := s.ClaimJourneyMilestone(2001, 1, "free")
	if err != nil || fb != 1000 || !jp2.Milestones[0].FreeClaimed {
		t.Fatalf("claim free tier 1 failed: beans=%d err=%v", fb, err)
	}
	// Deluxe track requires one-time permanent unlock (no seasonal expiry)
	if _, _, _, _, err := s.ClaimJourneyMilestone(2001, 1, "deluxe"); err == nil {
		t.Fatal("deluxe claim must require pass_journey_deluxe unlock")
	}
	if _, _, err := s.UnlockPlatformProduct(2001, "pass_journey_deluxe", "steam", "rcpt_pass_01"); err != nil {
		t.Fatalf("unlock pass_journey_deluxe: %v", err)
	}
	db, granted, jp3, prof, err := s.ClaimJourneyMilestone(2001, 1, "deluxe")
	if err != nil || db != 1500 || granted == "" || !jp3.Milestones[0].DeluxeClaimed || !containsString(prof.OwnedFrames, "frame_dao_lotus") {
		t.Fatalf("claim deluxe tier 1 failed: beans=%d granted=%s err=%v", db, granted, err)
	}

	// 3. Voluntary rewarded bonus & Permanent Ad-Free Card
	if _, _, _, err := s.ClaimVoluntaryRewardedBonus(2001, "lobby_bonus", false); err == nil {
		t.Fatal("must not grant ad bonus without voluntary ad completion or ad-free card")
	}
	if _, _, err := s.UnlockPlatformProduct(2001, "perk_ad_free", "wx", "rcpt_adfree_01"); err != nil {
		t.Fatalf("unlock perk_ad_free: %v", err)
	}
	bonus, skipped, prof2, err := s.ClaimVoluntaryRewardedBonus(2001, "lobby_bonus", false)
	if err != nil || bonus != 600 || !skipped || !prof2.PermanentAdFree {
		t.Fatalf("permanent ad-free card must skip ad and grant +600 beans: bonus=%d skipped=%v err=%v", bonus, skipped, err)
	}

	// 4. Every catalog item strictly enforces ZeroStatCosmetic == true AND CombatBonus == 0 (Zero Pay-to-Win!)
	shopItems := s.ListShop(2001)
	if err := ValidateFairCatalog(shopItems); err != nil {
		t.Fatalf("fair catalog validation failed: %v", err)
	}
	for _, it := range shopItems {
		if !it.ZeroStatCosmetic || it.CombatBonus != 0 {
			t.Fatalf("Pay-to-Win violation: shop item %s has ZeroStatCosmetic=%v CombatBonus=%d", it.ItemID, it.ZeroStatCosmetic, it.CombatBonus)
		}
	}
	// Verify validator rejects any hypothetical non-zero combat_bonus item
	if err := ValidateFairCatalog([]ShopItem{{ItemID: "illegal_p2w", ZeroStatCosmetic: true, CombatBonus: 10}}); err == nil {
		t.Fatal("ValidateFairCatalog must reject any item with CombatBonus != 0")
	}

	// 5. DLC unlock grants curated zero-stat Spring Festival cosmetic bundle including room-shared theme
	if _, prof3, err := s.UnlockPlatformProduct(2001, "dlc_cny_fortune_pack", "steam", "rcpt_dlc_01"); err != nil || prof3.EquippedTheme != "theme_cny_fortune" {
		t.Fatalf("dlc unlock failed: theme=%s err=%v", prof3.EquippedTheme, err)
	}
}
