package rules

import (
	"testing"

	"doudizhu_server/pb"
)

func TestLaiziHandClassificationAndBombHierarchy(t *testing.T) {
	// Active Tian/Di laizi ranks: 5 (rank 2 -> cards 8..11) and 9 (rank 6 -> cards 24..27)
	laizi := []int{2, 6}

	// 1. Soft bomb: three 7s (16,17,18) + one laizi 5 (8) -> HAND_SOFT_BOMB (rank 4 = 7)
	softBomb := ClassifyWithLaizi([]uint32{16, 17, 18, 8}, laizi)
	if softBomb.Type != pb.HandType_HAND_SOFT_BOMB || softBomb.MainRank != 4 {
		t.Fatalf("expected HAND_SOFT_BOMB rank 4, got %+v", softBomb)
	}

	// 2. Hard bomb: four 3s (0,1,2,3) -> HAND_BOMB (beats any soft bomb even if soft bomb rank is higher!)
	hardBomb3 := ClassifyWithLaizi([]uint32{0, 1, 2, 3}, laizi)
	if hardBomb3.Type != pb.HandType_HAND_BOMB {
		t.Fatalf("expected HAND_BOMB, got %+v", hardBomb3)
	}
	if !CanBeatWithLaizi(softBomb, hardBomb3) || CanBeatWithLaizi(hardBomb3, softBomb) {
		t.Fatalf("hard bomb 3333 must beat soft bomb 777+W")
	}

	// 3. Pure Laizi Bomb: 4 wilds (8,9,24,25) -> HAND_PURE_LAIZI_BOMB (beats hard bomb 2222!)
	hardBomb2 := ClassifyWithLaizi([]uint32{48, 49, 50, 51}, laizi)
	pureLaiziBomb := ClassifyWithLaizi([]uint32{8, 9, 24, 25}, laizi)
	if pureLaiziBomb.Type != pb.HandType_HAND_PURE_LAIZI_BOMB {
		t.Fatalf("expected HAND_PURE_LAIZI_BOMB, got %+v", pureLaiziBomb)
	}
	if !CanBeatWithLaizi(hardBomb2, pureLaiziBomb) {
		t.Fatalf("pure laizi bomb must beat hard bomb 2222")
	}

	// 4. Rocket beats Pure Laizi Bomb
	rocket := ClassifyWithLaizi([]uint32{SmallJoker, BigJoker}, laizi)
	if !CanBeatWithLaizi(pureLaiziBomb, rocket) {
		t.Fatalf("rocket must beat pure laizi bomb")
	}

	// 5. Wildcard straight: 3(0), 4(4), Wild(8=5), 6(12), Wild(24=9 acting as 7) -> Straight 3..7 (MainRank 4)
	straight := ClassifyWithLaizi([]uint32{0, 4, 8, 12, 24}, laizi)
	if straight.Type != pb.HandType_HAND_STRAIGHT || straight.SeqLen != 5 {
		t.Fatalf("expected 5-card laizi straight, got %+v", straight)
	}

	// 6. Joker + laizi is INVALID (cannot fake a Rocket or Pair of Jokers)
	badRocket := ClassifyWithLaizi([]uint32{SmallJoker, 8}, laizi)
	if badRocket.Type != pb.HandType_HAND_INVALID {
		t.Fatalf("joker + laizi must be invalid, got %+v", badRocket)
	}

	// 7. Wildcard pair & straight beat natural pair & natural straight seamlessly (MainRank & SeqLen match Classify)
	natPair5 := Classify([]uint32{8, 9}) // natural pair of 5s (rank 2, SeqLen 1)
	wildPair7 := ClassifyWithLaizi([]uint32{16, 24}, laizi) // 7(rank 4) + wild 9(24) -> pair of 7s
	if !CanBeatWithLaizi(natPair5, wildPair7) {
		t.Fatalf("wild pair of 7s %+v must beat natural pair of 5s %+v", wildPair7, natPair5)
	}
	natStraight37 := Classify([]uint32{0, 4, 8, 12, 16}) // 3-4-5-6-7 (MainRank=0, SeqLen=5)
	wildStraight48 := ClassifyForBeatWithLaizi([]uint32{4, 12, 16, 20, 8}, natStraight37, laizi) // 4,6,7,8 + wild(5) -> 4-5-6-7-8 (MainRank=1)
	if wildStraight48.Type != pb.HandType_HAND_STRAIGHT || wildStraight48.MainRank != 1 {
		t.Fatalf("wild straight 4..8 must beat natural straight 3..7, got %+v", wildStraight48)
	}

	// 8. Wildcard hints find soft bomb or straight to beat a high single/pair
	hand := []uint32{16, 17, 18, 8, 40, 41}
	hints := FindHintsWithLaizi(hand, Evaluation{Type: pb.HandType_HAND_PAIR, MainRank: 11, SeqLen: 1, Count: 2}, laizi)
	if len(hints) == 0 {
		t.Fatalf("expected laizi hints to beat pair of Aces")
	}
}

func TestTwoPlayerDeckAndSwapThreePicker(t *testing.T) {
	deck := NewTwoPlayerDeck(777)
	if len(deck) != TwoPlayerDeckSize {
		t.Fatalf("expected 46 cards in 2-player deck, got %d", len(deck))
	}
	seen := make(map[uint32]bool)
	for _, c := range deck {
		if c < 8 || c >= DeckSize || seen[c] {
			t.Fatalf("invalid or duplicate card %d in 2-player deck", c)
		}
		seen[c] = true
	}

	swap := PickSwapThreeCards([]uint32{53, 52, 48, 49, 0, 4, 12, 20, 21, 22, 23})
	if len(swap) != 3 {
		t.Fatalf("expected 3 swap cards, got %d", len(swap))
	}
	for _, c := range swap {
		if c >= 48 {
			t.Fatalf("swap picker should not give away 2s or Jokers: picked %d", c)
		}
	}
}
