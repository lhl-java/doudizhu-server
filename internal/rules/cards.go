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
	SmallJoker  uint32 = 52
	BigJoker    uint32 = 53
	DeckSize           = 54
	TwoDeckSize        = 108
)

// Rank returns the Doudizhu strength rank for a card ID (0..53 single deck, 0..107 two decks):
// 0=3, 1=4, ..., 10=K, 11=A, 12=2, 13=SmallJoker, 14=BigJoker.
func Rank(card uint32) int {
	c := card % DeckSize
	if c == SmallJoker {
		return 13
	}
	if c == BigJoker {
		return 14
	}
	return int(c / 4)
}

// Suit returns 0=Spade, 1=Heart, 2=Club, 3=Diamond, or 4 for Jokers.
func Suit(card uint32) int {
	c := card % DeckSize
	if c >= SmallJoker {
		return 4
	}
	return int(c % 4)
}

// Evaluation holds the canonical classification of a played card set.
type Evaluation struct {
	Type     pb.HandType
	MainRank int
	SeqLen   int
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

// NewNoShuffleDeck creates a high-excitement "不洗牌" (No-Shuffle) 54-card deck by
// keeping natural rank clusters (pairs/triples/bombs/runs) intact in 3..5-card packets
// before shuffling packet order, producing dramatic bomb & airplane hands.
func NewNoShuffleDeck(seed int64) []uint32 {
	if seed == 0 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err == nil {
			seed = int64(binary.LittleEndian.Uint64(b[:]))
		}
		if seed == 0 {
			seed = 1
		}
	}
	rng := mrand.New(mrand.NewSource(seed))

	// Group by rank (13 quad packets + 1 joker pair packet)
	packets := make([][]uint32, 0, 14)
	for r := 0; r < 13; r++ {
		pkt := []uint32{uint32(r*4 + 0), uint32(r*4 + 1), uint32(r*4 + 2), uint32(r*4 + 3)}
		rng.Shuffle(len(pkt), func(i, j int) { pkt[i], pkt[j] = pkt[j], pkt[i] })
		// With 40% probability split a quad into two 2-card pairs to add straights/double-straights variety
		if rng.Intn(100) < 40 {
			packets = append(packets, pkt[:2], pkt[2:])
		} else {
			packets = append(packets, pkt)
		}
	}
	packets = append(packets, []uint32{SmallJoker, BigJoker})

	rng.Shuffle(len(packets), func(i, j int) { packets[i], packets[j] = packets[j], packets[i] })
	deck := make([]uint32, 0, DeckSize)
	for _, pkt := range packets {
		deck = append(deck, pkt...)
	}
	// Lightly swap 4 random pairs so bottom 3 cards & hand edges stay unpredictable
	for k := 0; k < 4; k++ {
		i := rng.Intn(DeckSize)
		j := rng.Intn(DeckSize)
		deck[i], deck[j] = deck[j], deck[i]
	}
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
		if c >= TwoDeckSize || seen[c] || !have[c] {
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

	if n >= 5 && len(singles) == n && singles[len(singles)-1] <= 11 && isConsecutive(singles) {
		return Evaluation{Type: pb.HandType_HAND_STRAIGHT, MainRank: singles[0], SeqLen: n, Count: n}
	}

	if n >= 6 && n%2 == 0 && len(pairs) == n/2 && pairs[len(pairs)-1] <= 11 && isConsecutive(pairs) {
		return Evaluation{Type: pb.HandType_HAND_DOUBLE_STRAIGHT, MainRank: pairs[0], SeqLen: len(pairs), Count: n}
	}

	if n >= 6 && n%3 == 0 && len(triples) == n/3 && triples[len(triples)-1] <= 11 && isConsecutive(triples) {
		return Evaluation{Type: pb.HandType_HAND_AIRPLANE, MainRank: triples[0], SeqLen: len(triples), Count: n}
	}

	if n >= 8 && n%4 == 0 {
		k := n / 4
		if start, ok := findHighestTripleRun(&counts, k); ok {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE_SINGLES, MainRank: start, SeqLen: k, Count: n}
		}
	}

	if n >= 10 && n%5 == 0 {
		k := n / 5
		if start, ok := findHighestTripleRunWithPairs(&counts, k); ok {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE_PAIRS, MainRank: start, SeqLen: k, Count: n}
		}
	}

	if n == 6 && len(quads) == 1 {
		return Evaluation{Type: pb.HandType_HAND_FOUR_TWO_SINGLES, MainRank: quads[0], SeqLen: 1, Count: 6}
	}

	if n == 8 && len(quads) >= 1 && len(singles) == 0 && len(triples) == 0 {
		if len(quads) == 2 || (len(quads) == 1 && len(pairs) == 2) {
			mainRank := quads[len(quads)-1]
			return Evaluation{Type: pb.HandType_HAND_FOUR_TWO_PAIRS, MainRank: mainRank, SeqLen: 1, Count: 8}
		}
	}

	return Evaluation{Type: pb.HandType_HAND_INVALID}
}

// CanBeat returns true if next is a valid hand that legally beats prev.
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

// FindHints enumerates legal beating plays ordered from smallest non-bomb to bomb/rocket.
func FindHints(hand []uint32, prev Evaluation) [][]uint32 {
	if len(hand) == 0 {
		return nil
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

	byRank := make([][]uint32, 15)
	for _, c := range sorted {
		byRank[Rank(c)] = append(byRank[Rank(c)], c)
	}

	var hints [][]uint32
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		if ev := Classify(sorted); ev.Type != pb.HandType_HAND_INVALID {
			hints = append(hints, sorted)
		}
		// Suggest smallest straight, pair, triple, and single for leading
		for start := 0; start <= 7; start++ {
			run := make([]uint32, 0, 12)
			for r := start; r <= 11 && len(byRank[r]) >= 1; r++ {
				run = append(run, byRank[r][0])
			}
			if len(run) >= 5 {
				hints = append(hints, run)
				break
			}
		}
		for r := 0; r < 13; r++ {
			if len(byRank[r]) == 3 {
				// Prefer triple+single if possible
				attached := false
				for kr := 0; kr < 13; kr++ {
					if kr != r && len(byRank[kr]) == 1 {
						hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0]})
						attached = true
						break
					}
				}
				if !attached {
					hints = append(hints, append([]uint32(nil), byRank[r][:3]...))
				}
				break
			}
		}
		for r := 0; r < 13; r++ {
			if len(byRank[r]) == 2 {
				hints = append(hints, []uint32{byRank[r][0], byRank[r][1]})
				break
			}
		}
		hints = append(hints, []uint32{sorted[0]})
		return hints
	}

	if prev.Type == pb.HandType_HAND_ROCKET {
		return nil
	}

	switch prev.Type {
	case pb.HandType_HAND_SINGLE:
		for r := prev.MainRank + 1; r < 15; r++ {
			if len(byRank[r]) >= 1 {
				hints = append(hints, []uint32{byRank[r][0]})
			}
		}
	case pb.HandType_HAND_PAIR:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 2 {
				hints = append(hints, []uint32{byRank[r][0], byRank[r][1]})
			}
		}
	case pb.HandType_HAND_TRIPLE:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 3 {
				hints = append(hints, append([]uint32(nil), byRank[r][:3]...))
			}
		}
	case pb.HandType_HAND_TRIPLE_SINGLE:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 3 {
				for kr := 0; kr < 15; kr++ {
					if kr != r && len(byRank[kr]) >= 1 {
						hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0]})
						break
					}
				}
			}
		}
	case pb.HandType_HAND_TRIPLE_PAIR:
		for r := prev.MainRank + 1; r < 13; r++ {
			if len(byRank[r]) >= 3 {
				for kr := 0; kr < 13; kr++ {
					if kr != r && len(byRank[kr]) >= 2 {
						hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0], byRank[kr][1]})
						break
					}
				}
			}
		}
	case pb.HandType_HAND_STRAIGHT:
		for start := prev.MainRank + 1; start+prev.SeqLen-1 <= 11; start++ {
			cand := make([]uint32, 0, prev.SeqLen)
			ok := true
			for r := start; r < start+prev.SeqLen; r++ {
				if len(byRank[r]) < 1 {
					ok = false
					break
				}
				cand = append(cand, byRank[r][0])
			}
			if ok {
				hints = append(hints, cand)
			}
		}
	case pb.HandType_HAND_DOUBLE_STRAIGHT:
		for start := prev.MainRank + 1; start+prev.SeqLen-1 <= 11; start++ {
			cand := make([]uint32, 0, prev.SeqLen*2)
			ok := true
			for r := start; r < start+prev.SeqLen; r++ {
				if len(byRank[r]) < 2 {
					ok = false
					break
				}
				cand = append(cand, byRank[r][0], byRank[r][1])
			}
			if ok {
				hints = append(hints, cand)
			}
		}
	case pb.HandType_HAND_AIRPLANE:
		for start := prev.MainRank + 1; start+prev.SeqLen-1 <= 11; start++ {
			cand := make([]uint32, 0, prev.SeqLen*3)
			ok := true
			for r := start; r < start+prev.SeqLen; r++ {
				if len(byRank[r]) < 3 {
					ok = false
					break
				}
				cand = append(cand, byRank[r][0], byRank[r][1], byRank[r][2])
			}
			if ok {
				hints = append(hints, cand)
			}
		}
	}

	// Bombs & Rocket
	minBomb := 0
	if prev.Type == pb.HandType_HAND_BOMB {
		minBomb = prev.MainRank + 1
	}
	for r := minBomb; r < 13; r++ {
		if len(byRank[r]) == 4 {
			hints = append(hints, append([]uint32(nil), byRank[r][:4]...))
		}
	}
	if len(byRank[13]) == 1 && len(byRank[14]) == 1 {
		hints = append(hints, []uint32{SmallJoker, BigJoker})
	}
	return hints
}

// FindAutoPlay selects a deterministic legal move for trusteeship (托管), timeout, or companion seats.
func FindAutoPlay(hand []uint32, prev Evaluation) ([]uint32, bool) {
	hints := FindHints(hand, prev)
	if len(hints) == 0 {
		return nil, true
	}
	return hints[0], false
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
