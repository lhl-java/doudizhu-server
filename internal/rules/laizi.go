package rules

import (
	"crypto/rand"
	"encoding/binary"
	"math/big"
	mrand "math/rand"
	"sort"

	"doudizhu_server/pb"
)

// TwoPlayerDeckSize is 46 cards (standard 54-card deck with all 3s [0..3] and 4s [4..7] removed),
// matching Tencent Huanle Doudizhu's official 2-player (二人斗地主) rule.
const TwoPlayerDeckSize = 46

// NewTwoPlayerDeck returns a shuffled 46-card deck (cards 8..53: 5..2 + Small/Big Joker).
func NewTwoPlayerDeck(seed int64) []uint32 {
	deck := make([]uint32, 0, TwoPlayerDeckSize)
	for c := uint32(8); c < DeckSize; c++ {
		deck = append(deck, c)
	}
	if seed == 0 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err == nil {
			for i := len(deck) - 1; i > 0; i-- {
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
	rng.Shuffle(len(deck), func(i, j int) {
		deck[i], deck[j] = deck[j], deck[i]
	})
	return deck
}

// PickRandomLaiziRank picks a random rank in 0..12 (3..2, never Jokers) distinct from excludeRank (-1 for none).
func PickRandomLaiziRank(seed int64, excludeRank int) int {
	candidates := make([]int, 0, 13)
	for r := 0; r < 13; r++ {
		if r != excludeRank {
			candidates = append(candidates, r)
		}
	}
	if seed == 0 {
		if n, err := rand.Int(rand.Reader, big.NewInt(int64(len(candidates)))); err == nil {
			return candidates[int(n.Int64())]
		}
		seed = 1
	}
	rng := mrand.New(mrand.NewSource(seed))
	return candidates[rng.Intn(len(candidates))]
}

// IsLaiziCard reports whether card ID is a wild (Laizi) card under active laiziRanks.
// Jokers are never wild.
func IsLaiziCard(card uint32, laiziRanks []int) bool {
	if card >= SmallJoker || len(laiziRanks) == 0 {
		return false
	}
	r := Rank(card)
	for _, lr := range laiziRanks {
		if lr >= 0 && lr <= 12 && r == lr {
			return true
		}
	}
	return false
}

// BombPowerTier returns the Tencent Huanle Doudizhu bomb hierarchy:
// 0 = non-bomb, 1 = Soft Bomb (含癞子), 2 = Hard Bomb (纯自然四张),
// 3 = Pure Laizi Bomb (纯四张癞子), 4 = Rocket (王炸).
func BombPowerTier(t pb.HandType) int {
	switch t {
	case pb.HandType_HAND_SOFT_BOMB:
		return 1
	case pb.HandType_HAND_BOMB:
		return 2
	case pb.HandType_HAND_PURE_LAIZI_BOMB:
		return 3
	case pb.HandType_HAND_ROCKET:
		return 4
	default:
		return 0
	}
}

// CanBeatWithLaizi compares two evaluations using full Laizi bomb hierarchy.
func CanBeatWithLaizi(prev, next Evaluation) bool {
	if next.Type == pb.HandType_HAND_INVALID || next.Type == pb.HandType_HAND_PASS {
		return false
	}
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		return true
	}
	pTier := BombPowerTier(prev.Type)
	nTier := BombPowerTier(next.Type)
	if nTier > 0 || pTier > 0 {
		if nTier != pTier {
			return nTier > pTier
		}
		return next.MainRank > prev.MainRank
	}
	if prev.Type != next.Type || prev.Count != next.Count || prev.SeqLen != next.SeqLen {
		return false
	}
	return next.MainRank > prev.MainRank
}

// ClassifyWithLaizi returns the strongest valid evaluation of cards under active laiziRanks.
func ClassifyWithLaizi(cards []uint32, laiziRanks []int) Evaluation {
	all := ClassifyAllWithLaizi(cards, laiziRanks)
	if len(all) == 0 {
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	}
	return all[0]
}

// ClassifyForBeatWithLaizi chooses the strongest legal interpretation of cards that beats prev.
// When prev is empty (free lead), returns ClassifyWithLaizi(cards, laiziRanks).
func ClassifyForBeatWithLaizi(cards []uint32, prev Evaluation, laiziRanks []int) Evaluation {
	all := ClassifyAllWithLaizi(cards, laiziRanks)
	if len(all) == 0 {
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	}
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		return all[0]
	}
	for _, ev := range all {
		if CanBeatWithLaizi(prev, ev) {
			return ev
		}
	}
	return Evaluation{Type: pb.HandType_HAND_INVALID}
}

// ClassifyAllWithLaizi enumerates all legal hand interpretations for cards under active laiziRanks,
// ordered from highest priority (Pure Laizi Bomb -> Hard Bomb -> Soft Bomb -> non-bombs by highest MainRank).
func ClassifyAllWithLaizi(cards []uint32, laiziRanks []int) []Evaluation {
	n := len(cards)
	if n == 0 {
		return nil
	}
	seen := make(map[uint32]struct{}, n)
	var natCounts [15]int
	natTotal := 0
	wildCount := 0
	maxWildRank := -1
	hasJoker := false

	for _, c := range cards {
		if c >= DeckSize {
			return nil
		}
		if _, dup := seen[c]; dup {
			return nil
		}
		seen[c] = struct{}{}
		if IsLaiziCard(c, laiziRanks) {
			wildCount++
			if r := Rank(c); r > maxWildRank {
				maxWildRank = r
			}
		} else {
			r := Rank(c)
			natCounts[r]++
			natTotal++
			if r >= 13 {
				hasJoker = true
			}
		}
	}

	if wildCount == 0 {
		ev := Classify(cards)
		if ev.Type == pb.HandType_HAND_INVALID {
			return nil
		}
		return []Evaluation{ev}
	}

	out := make([]Evaluation, 0, 8)
	addUnique := func(ev Evaluation) {
		for _, ex := range out {
			if ex == ev {
				return
			}
		}
		out = append(out, ev)
	}

	// 1. Single: wild card played alone takes its own printed rank
	if n == 1 {
		addUnique(Evaluation{Type: pb.HandType_HAND_SINGLE, MainRank: maxWildRank, SeqLen: 1, Count: 1})
		return out
	}

	// Jokers cannot be substituted by wilds for 2..4 card homogeneous sets, nor in straights.
	// They CAN appear as single kickers in Triple+Single, Four+2Singles, or Airplane+Singles!
	distinctNatRanks := 0
	singleNatRank := -1
	for r := 0; r < 15; r++ {
		if natCounts[r] > 0 {
			distinctNatRanks++
			singleNatRank = r
		}
	}

	// 2. Pure Laizi Bomb (4 wilds) & Soft Bomb (1..3 wilds + matching naturals)
	if n == 4 && !hasJoker {
		if wildCount == 4 {
			addUnique(Evaluation{Type: pb.HandType_HAND_PURE_LAIZI_BOMB, MainRank: maxWildRank, SeqLen: 1, Count: 4})
		} else if distinctNatRanks == 1 {
			addUnique(Evaluation{Type: pb.HandType_HAND_SOFT_BOMB, MainRank: singleNatRank, SeqLen: 1, Count: 4})
		}
	}

	// 3. Pair (n == 2, no jokers)
	if n == 2 && !hasJoker {
		if natTotal == 0 {
			addUnique(Evaluation{Type: pb.HandType_HAND_PAIR, MainRank: maxWildRank, SeqLen: 1, Count: 2})
		} else if distinctNatRanks == 1 {
			addUnique(Evaluation{Type: pb.HandType_HAND_PAIR, MainRank: singleNatRank, SeqLen: 1, Count: 2})
		}
	}

	// 4. Triple (n == 3, no jokers)
	if n == 3 && !hasJoker {
		if natTotal == 0 {
			addUnique(Evaluation{Type: pb.HandType_HAND_TRIPLE, MainRank: maxWildRank, SeqLen: 1, Count: 3})
		} else if distinctNatRanks == 1 {
			addUnique(Evaluation{Type: pb.HandType_HAND_TRIPLE, MainRank: singleNatRank, SeqLen: 1, Count: 3})
		}
	}

	// 5. Triple + Single (n == 4)
	if n == 4 {
		for r := 12; r >= 0; r-- {
			need := 3 - natCounts[r]
			if need >= 0 && need <= wildCount {
				// Remaining 1 card (natural or wild) is a valid single kicker
				remNat := natTotal - natCounts[r]
				if remNat+(wildCount-need) == 1 {
					addUnique(Evaluation{Type: pb.HandType_HAND_TRIPLE_SINGLE, MainRank: r, SeqLen: 1, Count: 4})
				}
			}
		}
	}

	// 6. Triple + Pair (n == 5, no jokers since pair cannot include a joker)
	if n == 5 && !hasJoker {
		for r := 12; r >= 0; r-- {
			needTriple := 3 - natCounts[r]
			if needTriple < 0 || needTriple > wildCount {
				continue
			}
			remWild := wildCount - needTriple
			// Check if remaining naturals + remWild can form a pair of any rank p != r
			if canFormPairsExcluding(natCounts, r, 1, remWild) {
				addUnique(Evaluation{Type: pb.HandType_HAND_TRIPLE_PAIR, MainRank: r, SeqLen: 1, Count: 5})
			}
		}
	}

	// 7. Straight (n >= 5 && n <= 12, no 2s or jokers; MainRank == start rank, matching Classify())
	if n >= 5 && n <= 12 && !hasJoker && natCounts[12] == 0 {
		for start := 12 - n; start >= 0; start-- {
			if canFillConsecutiveWindow(natCounts, start, n, 1, wildCount) {
				addUnique(Evaluation{Type: pb.HandType_HAND_STRAIGHT, MainRank: start, SeqLen: n, Count: n})
			}
		}
	}

	// 8. Double Straight (n >= 6 && n%2 == 0, no 2s or jokers; MainRank == start rank)
	if n >= 6 && n%2 == 0 && !hasJoker && natCounts[12] == 0 {
		seqLen := n / 2
		if seqLen <= 12 {
			for start := 12 - seqLen; start >= 0; start-- {
				if canFillConsecutiveWindow(natCounts, start, seqLen, 2, wildCount) {
					addUnique(Evaluation{Type: pb.HandType_HAND_DOUBLE_STRAIGHT, MainRank: start, SeqLen: seqLen, Count: n})
				}
			}
		}
	}

	// 9. Four + 2 Singles (n == 6) and Four + 2 Pairs (n == 8)
	if n == 6 {
		for r := 12; r >= 0; r-- {
			needFour := 4 - natCounts[r]
			if needFour >= 0 && needFour <= wildCount {
				addUnique(Evaluation{Type: pb.HandType_HAND_FOUR_TWO_SINGLES, MainRank: r, SeqLen: 1, Count: 6})
			}
		}
	}
	if n == 8 && !hasJoker {
		for r := 12; r >= 0; r-- {
			needFour := 4 - natCounts[r]
			if needFour < 0 || needFour > wildCount {
				continue
			}
			if canFormPairsExcluding(natCounts, r, 2, wildCount-needFour) {
				addUnique(Evaluation{Type: pb.HandType_HAND_FOUR_TWO_PAIRS, MainRank: r, SeqLen: 1, Count: 8})
			}
		}
	}

	// 10. Airplane (pure / +singles / +pairs; MainRank == start rank)
	if n >= 6 {
		// Pure airplane (n = 3*k, k >= 2)
		if n%3 == 0 && !hasJoker && natCounts[12] == 0 {
			k := n / 3
			if k >= 2 && k <= 12 {
				for start := 12 - k; start >= 0; start-- {
					if canFillConsecutiveWindow(natCounts, start, k, 3, wildCount) {
						addUnique(Evaluation{Type: pb.HandType_HAND_AIRPLANE, MainRank: start, SeqLen: k, Count: n})
					}
				}
			}
		}
		// Airplane + k singles (n = 4*k, k >= 2)
		if n%4 == 0 {
			k := n / 4
			if k >= 2 && k <= 12 {
				for start := 12 - k; start >= 0; start-- {
					need := 0
					for r := start; r < start+k; r++ {
						if natCounts[r] > 3 {
							continue
						}
						need += 3 - natCounts[r]
					}
					if need <= wildCount {
						addUnique(Evaluation{Type: pb.HandType_HAND_AIRPLANE_SINGLES, MainRank: start, SeqLen: k, Count: n})
					}
				}
			}
		}
		// Airplane + k pairs (n = 5*k, k >= 2, no jokers)
		if n%5 == 0 && !hasJoker {
			k := n / 5
			if k >= 2 && k <= 12 {
				for start := 12 - k; start >= 0; start-- {
					rem := natCounts
					need := 0
					for r := start; r < start+k; r++ {
						if rem[r] >= 3 {
							rem[r] -= 3
						} else {
							need += 3 - rem[r]
							rem[r] = 0
						}
					}
					if need > wildCount {
						continue
					}
					if canPartitionIntoPairs(rem, k, wildCount-need) {
						addUnique(Evaluation{Type: pb.HandType_HAND_AIRPLANE_PAIRS, MainRank: start, SeqLen: k, Count: n})
					}
				}
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := BombPowerTier(out[i].Type), BombPowerTier(out[j].Type)
		if ti != tj {
			return ti > tj
		}
		if out[i].MainRank != out[j].MainRank {
			return out[i].MainRank > out[j].MainRank
		}
		return out[i].Type > out[j].Type
	})
	return out
}

func canFillConsecutiveWindow(natCounts [15]int, start, length, targetPerRank, wildCount int) bool {
	need := 0
	for r := 0; r < 15; r++ {
		inWin := r >= start && r < start+length
		if !inWin {
			if natCounts[r] > 0 {
				return false
			}
		} else {
			if natCounts[r] > targetPerRank {
				return false
			}
			need += targetPerRank - natCounts[r]
		}
	}
	return need <= wildCount
}

func canFormPairsExcluding(natCounts [15]int, excludeRank, pairsNeeded, remWild int) bool {
	rem := natCounts
	rem[excludeRank] = 0
	return canPartitionIntoPairs(rem, pairsNeeded, remWild)
}

func canPartitionIntoPairs(rem [15]int, pairsNeeded, remWild int) bool {
	if rem[13] > 0 || rem[14] > 0 {
		return false
	}
	needWild := 0
	pairsFormed := 0
	for r := 0; r < 13; r++ {
		c := rem[r]
		if c == 0 {
			continue
		}
		if c%2 == 1 {
			needWild++
			pairsFormed += (c + 1) / 2
		} else {
			pairsFormed += c / 2
		}
	}
	if needWild > remWild {
		return false
	}
	leftoverWild := remWild - needWild
	if leftoverWild%2 != 0 {
		return false
	}
	pairsFormed += leftoverWild / 2
	return pairsFormed == pairsNeeded
}

// FindHintsWithLaizi finds legal beating plays (or free-lead plays) supporting active Laizi ranks.
// Natural plays are prioritized first so wild cards are conserved when unnecessary.
func FindHintsWithLaizi(hand []uint32, prev Evaluation, laiziRanks []int) [][]uint32 {
	if len(laiziRanks) == 0 {
		return FindHints(hand, prev)
	}
	// Separate naturals and wilds
	naturals := make([]uint32, 0, len(hand))
	wilds := make([]uint32, 0, 8)
	for _, c := range hand {
		if IsLaiziCard(c, laiziRanks) {
			wilds = append(wilds, c)
		} else {
			naturals = append(naturals, c)
		}
	}
	if len(wilds) == 0 {
		return FindHints(hand, prev)
	}

	hints := make([][]uint32, 0, 16)
	seenSig := make(map[string]struct{})
	addHint := func(cand []uint32) {
		if len(cand) == 0 {
			return
		}
		ev := ClassifyForBeatWithLaizi(cand, prev, laiziRanks)
		if ev.Type == pb.HandType_HAND_INVALID {
			return
		}
		cp := append([]uint32(nil), cand...)
		SortCardsDesc(cp)
		sig := make([]byte, len(cp))
		for i, c := range cp {
			sig[i] = byte(c)
		}
		key := string(sig)
		if _, dup := seenSig[key]; dup {
			return
		}
		seenSig[key] = struct{}{}
		hints = append(hints, cp)
	}

	// 1. Natural hints first (conserve wilds)
	for _, h := range FindHints(naturals, prev) {
		addHint(h)
	}

	// Group naturals by rank ascending
	byRank := make([][]uint32, 15)
	for _, c := range naturals {
		byRank[Rank(c)] = append(byRank[Rank(c)], c)
	}

	// 2. Single wild card if needed
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_SINGLE {
		addHint([]uint32{wilds[len(wilds)-1]})
	}

	// 3. Pair / Triple using 1..2 wilds
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PAIR {
		for r := 0; r < 13; r++ {
			if len(byRank[r]) >= 1 {
				addHint([]uint32{byRank[r][0], wilds[0]})
			}
		}
		if len(wilds) >= 2 {
			addHint([]uint32{wilds[0], wilds[1]})
		}
	}
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_TRIPLE {
		for r := 0; r < 13; r++ {
			if len(byRank[r]) == 2 {
				addHint([]uint32{byRank[r][0], byRank[r][1], wilds[0]})
			} else if len(byRank[r]) == 1 && len(wilds) >= 2 {
				addHint([]uint32{byRank[r][0], wilds[0], wilds[1]})
			}
		}
	}

	// 4. Straight with 1..2 wilds when following a straight (MainRank == start rank)
	if prev.Type == pb.HandType_HAND_STRAIGHT && prev.SeqLen >= 5 {
		for start := prev.MainRank + 1; start <= 12-prev.SeqLen; start++ {
			if start < 0 {
				continue
			}
			cand := make([]uint32, 0, prev.SeqLen)
			wIdx := 0
			ok := true
			for r := start; r < start+prev.SeqLen; r++ {
				if len(byRank[r]) > 0 {
					cand = append(cand, byRank[r][0])
				} else if wIdx < len(wilds) {
					cand = append(cand, wilds[wIdx])
					wIdx++
				} else {
					ok = false
					break
				}
			}
			if ok {
				addHint(cand)
			}
		}
	}

	// 5. Soft Bombs (1..3 naturals of rank r + wilds = 4 cards)
	for r := 0; r < 13; r++ {
		cnt := len(byRank[r])
		if cnt >= 1 && cnt <= 3 && cnt+len(wilds) >= 4 {
			need := 4 - cnt
			cand := make([]uint32, 0, 4)
			cand = append(cand, byRank[r][:cnt]...)
			cand = append(cand, wilds[:need]...)
			addHint(cand)
		}
	}

	// 6. Pure Laizi Bomb (4 wilds)
	if len(wilds) >= 4 {
		addHint(wilds[:4])
	}

	// 7. Rocket from full hand
	if len(byRank[13]) == 1 && len(byRank[14]) == 1 {
		addHint([]uint32{SmallJoker, BigJoker})
	}

	return hints
}

// FindAutoPlayWithLaizi picks a smart legal play for bots & trusteeship in both normal and Laizi modes.
func FindAutoPlayWithLaizi(hand []uint32, prev Evaluation, laiziRanks []int) ([]uint32, bool) {
	if len(laiziRanks) == 0 {
		return FindAutoPlay(hand, prev)
	}
	// If entire remaining hand forms one valid beating play, play it immediately to win!
	if ev := ClassifyForBeatWithLaizi(hand, prev, laiziRanks); ev.Type != pb.HandType_HAND_INVALID {
		cp := append([]uint32(nil), hand...)
		SortCardsDesc(cp)
		return cp, false
	}
	hints := FindHintsWithLaizi(hand, prev, laiziRanks)
	if len(hints) == 0 {
		return nil, true
	}
	// Free lead: prefer non-bomb play if available so bots don't waste bombs on turn 1
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		for _, h := range hints {
			if BombPowerTier(ClassifyWithLaizi(h, laiziRanks).Type) == 0 {
				return h, false
			}
		}
	}
	return hints[0], false
}

// PickSwapThreeCards picks 3 weakest non-bomb cards for Swap-Three (换三张) bot/timeout auto-selection.
func PickSwapThreeCards(hand []uint32) []uint32 {
	if len(hand) <= 3 {
		return append([]uint32(nil), hand...)
	}
	var cnt [15]int
	for _, c := range hand {
		cnt[Rank(c)]++
	}
	cp := append([]uint32(nil), hand...)
	sort.SliceStable(cp, func(i, j int) bool {
		ri, rj := Rank(cp[i]), Rank(cp[j])
		// Keep bombs (4-of-a-kind) and Jokers/2s last
		pi := cnt[ri]*20 + ri
		pj := cnt[rj]*20 + rj
		if ri >= 12 {
			pi += 100
		}
		if rj >= 12 {
			pj += 100
		}
		return pi < pj
	})
	return cp[:3]
}
