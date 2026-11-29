package rules

import (
	"testing"

	"doudizhu_server/pb"
)

func card(rank, suit int) uint32 {
	if rank == 13 {
		return SmallJoker
	}
	if rank == 14 {
		return BigJoker
	}
	return uint32(rank*4 + suit)
}

func TestClassifyAllHandTypes(t *testing.T) {
	cases := []struct {
		name     string
		cards    []uint32
		wantType pb.HandType
		wantRank int
		wantLen  int
	}{
		{"single 3", []uint32{card(0, 0)}, pb.HandType_HAND_SINGLE, 0, 1},
		{"pair A", []uint32{card(11, 0), card(11, 1)}, pb.HandType_HAND_PAIR, 11, 1},
		{"triple 7", []uint32{card(4, 0), card(4, 1), card(4, 2)}, pb.HandType_HAND_TRIPLE, 4, 1},
		{"triple+single", []uint32{card(5, 0), card(5, 1), card(5, 2), card(0, 0)}, pb.HandType_HAND_TRIPLE_SINGLE, 5, 1},
		{"triple+pair", []uint32{card(5, 0), card(5, 1), card(5, 2), card(2, 0), card(2, 1)}, pb.HandType_HAND_TRIPLE_PAIR, 5, 1},
		{"straight 3-7", []uint32{card(0, 0), card(1, 1), card(2, 2), card(3, 3), card(4, 0)}, pb.HandType_HAND_STRAIGHT, 0, 5},
		{"invalid straight with 2", []uint32{card(8, 0), card(9, 1), card(10, 2), card(11, 3), card(12, 0)}, pb.HandType_HAND_INVALID, 0, 0},
		{"double straight 334455", []uint32{card(0, 0), card(0, 1), card(1, 0), card(1, 1), card(2, 0), card(2, 1)}, pb.HandType_HAND_DOUBLE_STRAIGHT, 0, 3},
		{"pure airplane 444555", []uint32{card(1, 0), card(1, 1), card(1, 2), card(2, 0), card(2, 1), card(2, 2)}, pb.HandType_HAND_AIRPLANE, 1, 2},
		{"airplane+singles", []uint32{card(1, 0), card(1, 1), card(1, 2), card(2, 0), card(2, 1), card(2, 2), card(8, 0), card(9, 1)}, pb.HandType_HAND_AIRPLANE_SINGLES, 1, 2},
		{"airplane+pairs", []uint32{card(3, 0), card(3, 1), card(3, 2), card(4, 0), card(4, 1), card(4, 2), card(0, 0), card(0, 1), card(9, 0), card(9, 1)}, pb.HandType_HAND_AIRPLANE_PAIRS, 3, 2},
		{"four+2 singles", []uint32{card(6, 0), card(6, 1), card(6, 2), card(6, 3), card(0, 0), card(1, 1)}, pb.HandType_HAND_FOUR_TWO_SINGLES, 6, 1},
		{"four+2 pairs", []uint32{card(6, 0), card(6, 1), card(6, 2), card(6, 3), card(0, 0), card(0, 1), card(1, 0), card(1, 1)}, pb.HandType_HAND_FOUR_TWO_PAIRS, 6, 1},
		{"bomb 2222", []uint32{card(12, 0), card(12, 1), card(12, 2), card(12, 3)}, pb.HandType_HAND_BOMB, 12, 1},
		{"rocket", []uint32{SmallJoker, BigJoker}, pb.HandType_HAND_ROCKET, 14, 1},
		{"duplicate card invalid", []uint32{card(0, 0), card(0, 0)}, pb.HandType_HAND_INVALID, 0, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := Classify(tc.cards)
			if ev.Type != tc.wantType || ev.MainRank != tc.wantRank || ev.SeqLen != tc.wantLen {
				t.Fatalf("Classify(%s) = %+v, want type=%v rank=%d len=%d", tc.name, ev, tc.wantType, tc.wantRank, tc.wantLen)
			}
		})
	}
}

func TestCanBeat(t *testing.T) {
	s3 := Classify([]uint32{card(0, 0)})
	sA := Classify([]uint32{card(11, 0)})
	p3 := Classify([]uint32{card(0, 0), card(0, 1)})
	bomb3 := Classify([]uint32{card(0, 0), card(0, 1), card(0, 2), card(0, 3)})
	bombK := Classify([]uint32{card(10, 0), card(10, 1), card(10, 2), card(10, 3)})
	rocket := Classify([]uint32{SmallJoker, BigJoker})

	if !CanBeat(s3, sA) {
		t.Fatal("A should beat 3")
	}
	if CanBeat(sA, s3) {
		t.Fatal("3 must not beat A")
	}
	if CanBeat(s3, p3) {
		t.Fatal("pair must not beat single")
	}
	if !CanBeat(sA, bomb3) {
		t.Fatal("bomb should beat single")
	}
	if !CanBeat(bomb3, bombK) {
		t.Fatal("higher bomb should beat lower bomb")
	}
	if CanBeat(bombK, bomb3) {
		t.Fatal("lower bomb must not beat higher bomb")
	}
	if !CanBeat(bombK, rocket) {
		t.Fatal("rocket should beat any bomb")
	}
	if CanBeat(rocket, bombK) {
		t.Fatal("nothing should beat rocket")
	}
}

func TestFindHints(t *testing.T) {
	// Hand contains 4-8 straight, pair of Ks, and bomb of 2s
	hand := []uint32{
		card(1, 0), card(2, 0), card(3, 0), card(4, 0), card(5, 0),
		card(10, 0), card(10, 1),
		card(12, 0), card(12, 1), card(12, 2), card(12, 3),
	}
	prevStraight := Classify([]uint32{card(0, 0), card(1, 1), card(2, 2), card(3, 3), card(4, 1)})
	hints := FindHints(hand, prevStraight)
	if len(hints) < 2 {
		t.Fatalf("expected straight hint + bomb hint, got %d hints", len(hints))
	}
	if Classify(hints[0]).Type != pb.HandType_HAND_STRAIGHT {
		t.Fatalf("expected first hint to be higher straight, got %v", Classify(hints[0]).Type)
	}
	if Classify(hints[1]).Type != pb.HandType_HAND_BOMB {
		t.Fatalf("expected second hint to be bomb fallback, got %v", Classify(hints[1]).Type)
	}
}

func TestNoShuffleDeckValidAndClustered(t *testing.T) {
	deck := NewNoShuffleDeck(2026)
	if len(deck) != DeckSize {
		t.Fatalf("got %d cards, want %d", len(deck), DeckSize)
	}
	seen := make(map[uint32]bool, DeckSize)
	for _, c := range deck {
		if c >= DeckSize || seen[c] {
			t.Fatalf("invalid or duplicate card %d in no-shuffle deck", c)
		}
		seen[c] = true
	}
	// Count bombs across the 3 dealt 17-card hands over 5 seeds to confirm clustering works
	totalBombs := 0
	for seed := int64(1); seed <= 5; seed++ {
		d := NewNoShuffleDeck(seed)
		for p := 0; p < 3; p++ {
			var cnt [15]int
			for _, c := range d[p*17 : (p+1)*17] {
				cnt[Rank(c)]++
			}
			for r := 0; r < 13; r++ {
				if cnt[r] == 4 {
					totalBombs++
				}
			}
		}
	}
	if totalBombs < 5 {
		t.Fatalf("expected high bomb density in no-shuffle mode, got only %d bombs across 5 deals", totalBombs)
	}
}


