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
