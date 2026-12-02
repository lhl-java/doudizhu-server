package rules

import (
	"testing"

	"doudizhu_server/pb"
)

func TestBottomCardBonusMultiplier(t *testing.T) {
	// 1. Dual Jokers -> x4
	if m, lbl := EvaluateBottomBonus([]uint32{SmallJoker, BigJoker, 0}); m != 4 || lbl == "" {
		t.Fatalf("expected dual joker x4, got %d %q", m, lbl)
	}
	// 2. Trips/Leopard (three 7s: 16,17,18) -> x4
	if m, _ := EvaluateBottomBonus([]uint32{16, 17, 18}); m != 4 {
		t.Fatalf("expected leopard trips x4, got %d", m)
	}
	// 3. Straight flush (spade 5,6,7 -> 8,12,16) -> x4
	if m, _ := EvaluateBottomBonus([]uint32{8, 12, 16}); m != 4 {
		t.Fatalf("expected straight flush x4, got %d", m)
	}
	// 4. Flush non-straight (spade 3,7,K -> 0,16,40) -> x3
	if m, _ := EvaluateBottomBonus([]uint32{0, 16, 40}); m != 3 {
		t.Fatalf("expected flush x3, got %d", m)
	}
	// 5. Straight mixed suits (3♠,4♥,5♣ -> 0,5,10) -> x3
	if m, _ := EvaluateBottomBonus([]uint32{0, 5, 10}); m != 3 {
		t.Fatalf("expected straight x3, got %d", m)
	}
	// 6. Single Joker -> x2
	if m, _ := EvaluateBottomBonus([]uint32{BigJoker, 0, 9}); m != 2 {
		t.Fatalf("expected single joker x2, got %d", m)
	}
	// 7. Plain bottom -> x1
	if m, _ := EvaluateBottomBonus([]uint32{0, 9, 43}); m != 1 {
		t.Fatalf("expected plain x1, got %d", m)
	}
	// 8. 4-player 8-card bottom with 4 Jokers -> x4
	if m, _ := EvaluateBottomBonus([]uint32{52, 53, 106, 107, 0, 5, 10, 15}); m != 4 {
		t.Fatalf("expected 8-card bottom 4 jokers x4, got %d", m)
	}
}

func TestTwoDeckClassificationAndBombHierarchy(t *testing.T) {
	deck := NewTwoDeckShuffled(888)
	if len(deck) != TwoDeckSize {
		t.Fatalf("expected 108 cards, got %d", len(deck))
	}

	// Bomb hierarchy: 4-Bomb of 2s < 5-Bomb of 3s < 6-Bomb of 3s < 7-Bomb < 8-Bomb < 4-Joker Heaven Rocket
	b4 := ClassifyTwoDeck([]uint32{48, 49, 50, 51})
	b5 := ClassifyTwoDeck([]uint32{0, 1, 2, 3, 54})
	b6 := ClassifyTwoDeck([]uint32{0, 1, 2, 3, 54, 55})
	b7 := ClassifyTwoDeck([]uint32{0, 1, 2, 3, 54, 55, 56})
	b8 := ClassifyTwoDeck([]uint32{0, 1, 2, 3, 54, 55, 56, 57})
	hr := ClassifyTwoDeck([]uint32{52, 53, 106, 107})

	if b4.Type != pb.HandType_HAND_BOMB || b5.Type != pb.HandType_HAND_BOMB_5 || b6.Type != pb.HandType_HAND_BOMB_6 ||
		b7.Type != pb.HandType_HAND_BOMB_7 || b8.Type != pb.HandType_HAND_BOMB_8 || hr.Type != pb.HandType_HAND_HEAVEN_ROCKET {
		t.Fatalf("unexpected bomb classifications: %v %v %v %v %v %v", b4, b5, b6, b7, b8, hr)
	}
	if !CanBeatTwoDeck(b4, b5) || !CanBeatTwoDeck(b5, b6) || !CanBeatTwoDeck(b6, b7) || !CanBeatTwoDeck(b7, b8) || !CanBeatTwoDeck(b8, hr) {
		t.Fatal("two-deck bomb hierarchy violated")
	}
	if CanBeatTwoDeck(hr, b8) || CanBeatTwoDeck(b5, b4) {
		t.Fatal("reverse two-deck bomb hierarchy must be false")
	}

	// Pair of Big Jokers (53, 107) beats Pair of Small Jokers (52, 106)
	pSmall := ClassifyTwoDeck([]uint32{52, 106})
	pBig := ClassifyTwoDeck([]uint32{53, 107})
	if pSmall.Type != pb.HandType_HAND_PAIR || pBig.Type != pb.HandType_HAND_PAIR || !CanBeatTwoDeck(pSmall, pBig) {
		t.Fatalf("expected pair of big jokers to beat pair of small jokers: %+v vs %+v", pSmall, pBig)
	}
}
