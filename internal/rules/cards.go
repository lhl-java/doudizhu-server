package rules

import (
	"crypto/rand"
	"encoding/binary"
	"math/big"
	mrand "math/rand"
	"sort"

	"doudizhu_server/pb"
)

const (
	SmallJoker uint32 = 52
	BigJoker   uint32 = 53
	DeckSize          = 54
)

// Rank returns the Doudizhu strength rank for a card ID (0..53):
// 0=3, 1=4, ..., 10=K, 11=A, 12=2, 13=SmallJoker, 14=BigJoker.
func Rank(card uint32) int {
	if card == SmallJoker {
		return 13
	}
	if card == BigJoker {
		return 14
	}
	return int(card / 4)
}

// Suit returns 0=Spade, 1=Heart, 2=Club, 3=Diamond, or 4 for Jokers.
func Suit(card uint32) int {
	if card >= SmallJoker {
		return 4
	}
	return int(card % 4)
}

// Evaluation holds the canonical classification of a played card set.
type Evaluation struct {
	Type     pb.HandType
	MainRank int
	SeqLen   int // number of main-rank steps (1 for single/pair/triple/bomb; >=5 for straight; >=3 for double straight; >=2 for airplane)
	Count    int
}

// NewShuffledDeck returns a shuffled 54-card deck using crypto/rand when seed == 0,
// or a deterministic PRNG when seed != 0 (for reproducible unit tests & replays).
func NewShuffledDeck(seed int64) []uint32 {
	deck := make([]uint32, DeckSize)
	for i := 0; i < DeckSize; i++ {
		deck[i] = uint32(i)
	}
	if seed == 0 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err == nil {
			for i := DeckSize - 1; i > 0; i-- {
				n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
				if err != nil {
					break
				}
				j := int(n.Int64())
				deck[i], deck[j] = deck[j], deck[i]
			}
			return deck
		}
		seed = int64(binary.LittleEndian.Uint64(b[:]))
	}
	rng := mrand.New(mrand.NewSource(seed))
	rng.Shuffle(DeckSize, func(i, j int) {
		deck[i], deck[j] = deck[j], deck[i]
	})
	return deck
}

// SortCardsDesc sorts cards by Doudizhu rank descending, then suit ascending.
func SortCardsDesc(cards []uint32) {
	sort.Slice(cards, func(i, j int) bool {
		ri, rj := Rank(cards[i]), Rank(cards[j])
		if ri != rj {
			return ri > rj
		}
		return cards[i] < cards[j]
	})
}

// ContainsAll checks whether hand contains every card in subset without duplicates.
func ContainsAll(hand, subset []uint32) bool {
	if len(subset) == 0 || len(subset) > len(hand) {
		return false
	}
	have := make(map[uint32]bool, len(hand))
	for _, c := range hand {
		have[c] = true
	}
	seen := make(map[uint32]bool, len(subset))
	for _, c := range subset {
		if c >= DeckSize || seen[c] || !have[c] {
			return false
		}
		seen[c] = true
	}
	return true
}

// RemoveCards returns a new slice with subset removed from hand.
func RemoveCards(hand, subset []uint32) []uint32 {
	rm := make(map[uint32]bool, len(subset))
	for _, c := range subset {
		rm[c] = true
	}
	out := make([]uint32, 0, len(hand)-len(subset))
	for _, c := range hand {
		if !rm[c] {
			out = append(out, c)
		}
	}
	return out
}

// Classify evaluates any Doudizhu card combination.
func Classify(cards []uint32) Evaluation {
	n := len(cards)
	if n == 0 {
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	}
	var counts [15]int
	seen := make(map[uint32]bool, n)
	for _, c := range cards {
		if c >= DeckSize || seen[c] {
			return Evaluation{Type: pb.HandType_HAND_INVALID}
		}
		seen[c] = true
		counts[Rank(c)]++
	}

	// Rocket (Small + Big Joker)
	if n == 2 && counts[13] == 1 && counts[14] == 1 {
		return Evaluation{Type: pb.HandType_HAND_ROCKET, MainRank: 14, SeqLen: 1, Count: 2}
	}

	var singles, pairs, triples, quads []int
	for r := 0; r < 15; r++ {
		switch counts[r] {
		case 1:
			singles = append(singles, r)
		case 2:
			pairs = append(pairs, r)
		case 3:
			triples = append(triples, r)
		case 4:
			quads = append(quads, r)
		}
	}

	// 1..5 card non-sequence core patterns
	switch n {
	case 1:
		return Evaluation{Type: pb.HandType_HAND_SINGLE, MainRank: singles[0], SeqLen: 1, Count: 1}
	case 2:
		if len(pairs) == 1 {
			return Evaluation{Type: pb.HandType_HAND_PAIR, MainRank: pairs[0], SeqLen: 1, Count: 2}
		}
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	case 3:
		if len(triples) == 1 {
			return Evaluation{Type: pb.HandType_HAND_TRIPLE, MainRank: triples[0], SeqLen: 1, Count: 3}
		}
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	case 4:
		if len(quads) == 1 {
			return Evaluation{Type: pb.HandType_HAND_BOMB, MainRank: quads[0], SeqLen: 1, Count: 4}
		}
		if len(triples) == 1 && len(singles) == 1 {
			return Evaluation{Type: pb.HandType_HAND_TRIPLE_SINGLE, MainRank: triples[0], SeqLen: 1, Count: 4}
		}
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	case 5:
		if len(triples) == 1 && len(pairs) == 1 {
			return Evaluation{Type: pb.HandType_HAND_TRIPLE_PAIR, MainRank: triples[0], SeqLen: 1, Count: 5}
		}
	}

	// Straight: >= 5 consecutive single cards, max rank A (11)
	if n >= 5 && len(singles) == n && singles[len(singles)-1] <= 11 && isConsecutive(singles) {
		return Evaluation{Type: pb.HandType_HAND_STRAIGHT, MainRank: singles[0], SeqLen: n, Count: n}
	}

	// Double straight: >= 3 consecutive pairs, max rank A (11)
	if n >= 6 && n%2 == 0 && len(pairs) == n/2 && pairs[len(pairs)-1] <= 11 && isConsecutive(pairs) {
		return Evaluation{Type: pb.HandType_HAND_DOUBLE_STRAIGHT, MainRank: pairs[0], SeqLen: len(pairs), Count: n}
	}

	// Pure Airplane: k >= 2 consecutive triples, max rank A (11)
	if n >= 6 && n%3 == 0 && len(triples) == n/3 && triples[len(triples)-1] <= 11 && isConsecutive(triples) {
		return Evaluation{Type: pb.HandType_HAND_AIRPLANE, MainRank: triples[0], SeqLen: len(triples), Count: n}
	}

	// Airplane with single kickers: n == 4*k, k >= 2
	if n >= 8 && n%4 == 0 {
		k := n / 4
		if start, ok := findHighestTripleRun(&counts, k); ok {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE_SINGLES, MainRank: start, SeqLen: k, Count: n}
		}
	}

	// Airplane with pair kickers: n == 5*k, k >= 2
	if n >= 10 && n%5 == 0 {
		k := n / 5
		if start, ok := findHighestTripleRunWithPairs(&counts, k); ok {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE_PAIRS, MainRank: start, SeqLen: k, Count: n}
		}
	}

	// Four + 2 singles (n == 6)
	if n == 6 && len(quads) == 1 {
		return Evaluation{Type: pb.HandType_HAND_FOUR_TWO_SINGLES, MainRank: quads[0], SeqLen: 1, Count: 6}
	}

	// Four + 2 pairs (n == 8)
	if n == 8 && len(quads) >= 1 && len(singles) == 0 && len(triples) == 0 {
		if len(quads) == 2 || (len(quads) == 1 && len(pairs) == 2) {
			mainRank := quads[len(quads)-1]
			return Evaluation{Type: pb.HandType_HAND_FOUR_TWO_PAIRS, MainRank: mainRank, SeqLen: 1, Count: 8}
		}
	}

	return Evaluation{Type: pb.HandType_HAND_INVALID}
}

// CanBeat returns true if next is a valid hand that legally beats prev.
// If prev is HAND_INVALID or HAND_PASS (new trick), any valid non-pass hand wins.
func CanBeat(prev, next Evaluation) bool {
	if next.Type == pb.HandType_HAND_INVALID || next.Type == pb.HandType_HAND_PASS {
		return false
	}
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		return true
	}
	if prev.Type == pb.HandType_HAND_ROCKET {
		return false
	}
	if next.Type == pb.HandType_HAND_ROCKET {
		return true
	}
	if next.Type == pb.HandType_HAND_BOMB {
		if prev.Type != pb.HandType_HAND_BOMB {
			return true
		}
		return next.MainRank > prev.MainRank
	}
	if prev.Type == pb.HandType_HAND_BOMB {
		return false
	}
	return next.Type == prev.Type && next.SeqLen == prev.SeqLen && next.MainRank > prev.MainRank
}

// FindAutoPlay selects a deterministic legal move for trusteeship (托管) or timeout auto-play.
// Returns (cards, pass). If prev is empty/pass, always leads the lowest single card.
func FindAutoPlay(hand []uint32, prev Evaluation) ([]uint32, bool) {
	if len(hand) == 0 {
		return nil, true
	}
	sorted := make([]uint32, len(hand))
	copy(sorted, hand)
	sort.Slice(sorted, func(i, j int) bool {
		ri, rj := Rank(sorted[i]), Rank(sorted[j])
		if ri != rj {
			return ri < rj
		}
		return sorted[i] < sorted[j]
	})

	// Free lead: play lowest single (or entire hand if the whole remaining hand is a valid single play).
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		if eval := Classify(sorted); eval.Type != pb.HandType_HAND_INVALID {
			return sorted, false
		}
		return []uint32{sorted[0]}, false
	}

	// Group by rank ascending
	byRank := make([][]uint32, 15)
	for _, c := range sorted {
		r := Rank(c)
		byRank[r] = append(byRank[r], c)
	}

	switch prev.Type {
	case pb.HandType_HAND_SINGLE:
		for r := prev.MainRank + 1; r < 15; r++ {
			if len(byRank[r]) >= 1 {
				return []uint32{byRank[r][0]}, false
			}
		}
	case pb.HandType_HAND_PAIR:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 2 {
				return []uint32{byRank[r][0], byRank[r][1]}, false
			}
		}
	case pb.HandType_HAND_TRIPLE:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 3 {
				return byRank[r][:3], false
			}
		}
	case pb.HandType_HAND_TRIPLE_SINGLE:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 3 {
				for kr := 0; kr < 15; kr++ {
					if kr != r && len(byRank[kr]) >= 1 {
						return []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0]}, false
					}
				}
			}
		}
	case pb.HandType_HAND_TRIPLE_PAIR:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 3 {
				for kr := 0; kr < 13; kr++ {
					if kr != r && len(byRank[kr]) >= 2 {
						return []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0], byRank[kr][1]}, false
					}
				}
			}
		}
	}

	// Check bomb fallback (except against rocket)
	if prev.Type != pb.HandType_HAND_ROCKET {
		minBombRank := 0
		if prev.Type == pb.HandType_HAND_BOMB {
			minBombRank = prev.MainRank + 1
		}
		for r := minBombRank; r < 13; r++ {
			if len(byRank[r]) == 4 {
				return byRank[r][:4], false
			}
		}
		if len(byRank[13]) == 1 && len(byRank[14]) == 1 {
			return []uint32{SmallJoker, BigJoker}, false
		}
	}

	return nil, true
}

func isConsecutive(ranks []int) bool {
	for i := 1; i < len(ranks); i++ {
		if ranks[i] != ranks[i-1]+1 {
			return false
		}
	}
	return true
}

func findHighestTripleRun(counts *[15]int, k int) (int, bool) {
	for start := 11 - k + 1; start >= 0; start-- {
		ok := true
		for r := start; r < start+k; r++ {
			if counts[r] < 3 {
				ok = false
				break
			}
		}
		if ok {
			return start, true
		}
	}
	return 0, false
}

func findHighestTripleRunWithPairs(counts *[15]int, k int) (int, bool) {
	for start := 11 - k + 1; start >= 0; start-- {
		ok := true
		for r := start; r < start+k; r++ {
			if counts[r] < 3 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		// Remaining cards must all form pairs (even count per rank, no jokers)
		remPairs := 0
		valid := true
		for r := 0; r < 15; r++ {
			rem := counts[r]
			if r >= start && r < start+k {
				rem -= 3
			}
			if rem == 0 {
				continue
			}
			if rem%2 != 0 || r >= 13 {
				valid = false
				break
			}
			remPairs += rem / 2
		}
		if valid && remPairs == k {
			return start, true
		}
	}
	return 0, false
}
