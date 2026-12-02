package rules

import (
	"crypto/rand"
	"encoding/binary"
	"math/big"
	mrand "math/rand"
	"sort"

	"doudizhu_server/pb"
)

// NewTwoDeckShuffled returns a shuffled 108-card two-deck stack (0..107) for 4-player Doudizhu.
// Cards 0..53 are Deck 1, cards 54..107 are Deck 2; card%54 maps both decks to the same Rank & Suit.
func NewTwoDeckShuffled(seed int64) []uint32 {
	deck := make([]uint32, TwoDeckSize)
	for i := 0; i < TwoDeckSize; i++ {
		deck[i] = uint32(i)
	}
	if seed == 0 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err == nil {
			for i := TwoDeckSize - 1; i > 0; i-- {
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
	rng.Shuffle(TwoDeckSize, func(i, j int) {
		deck[i], deck[j] = deck[j], deck[i]
	})
	return deck
}

// EvaluateBottomBonus checks Tencent Huanle Doudizhu's iconic "掀底牌翻倍" bottom-card bonus multiplier!
//   - Standard 3-card bottom:
//     Dual Jokers (×4) > Trips/Leopard (×4) > Straight Flush (×4) > Flush (×3) > Straight (×3) > Single Joker (×2)
//   - 4-Player 8-card bottom:
//     4 Jokers (×4) > 3 Jokers (×3) > 4-of-a-kind Bomb in bottom (×2) > 2 Jokers (×2)
func EvaluateBottomBonus(bottom []uint32) (int32, string) {
	if len(bottom) == 3 {
		var ranks [3]int
		var suits [3]int
		smallJ, bigJ := 0, 0
		for i, c := range bottom {
			ranks[i] = Rank(c)
			suits[i] = Suit(c)
			if ranks[i] == 13 {
				smallJ++
			} else if ranks[i] == 14 {
				bigJ++
			}
		}
		if smallJ >= 1 && bigJ >= 1 {
			return 4, "双王底牌 ×4"
		}
		if smallJ+bigJ == 0 {
			if ranks[0] == ranks[1] && ranks[1] == ranks[2] {
				return 4, "豹子底牌 ×4"
			}
			sameSuit := suits[0] == suits[1] && suits[1] == suits[2]
			sr := []int{ranks[0], ranks[1], ranks[2]}
			sort.Ints(sr)
			isStraight := sr[2] <= 11 && sr[1] == sr[0]+1 && sr[2] == sr[1]+1
			if sameSuit && isStraight {
				return 4, "同花顺底牌 ×4"
			}
			if sameSuit {
				return 3, "同花底牌 ×3"
			}
			if isStraight {
				return 3, "顺子底牌 ×3"
			}
		}
		if smallJ+bigJ >= 1 {
			return 2, "单王底牌 ×2"
		}
		return 1, ""
	}

	if len(bottom) == 8 {
		var cnt [15]int
		jokers := 0
		maxSame := 0
		for _, c := range bottom {
			r := Rank(c)
			cnt[r]++
			if r >= 13 {
				jokers++
			} else if cnt[r] > maxSame {
				maxSame = cnt[r]
			}
		}
		if jokers >= 4 {
			return 4, "天降四王底牌 ×4"
		}
		if jokers == 3 {
			return 3, "天赐三王底牌 ×3"
		}
		if maxSame >= 4 {
			return 2, "底牌藏炸 ×2"
		}
		if jokers == 2 {
			return 2, "双王底牌 ×2"
		}
	}
	return 1, ""
}

// TwoDeckBombTier ranks 4-player two-deck bombs strictly:
// 0=non-bomb, 1=4-bomb, 2=5-bomb, 3=6-bomb, 4=7-bomb, 5=8-bomb, 6=Heaven Rocket (4 Jokers).
func TwoDeckBombTier(t pb.HandType) int {
	switch t {
	case pb.HandType_HAND_BOMB:
		return 1
	case pb.HandType_HAND_BOMB_5:
		return 2
	case pb.HandType_HAND_BOMB_6:
		return 3
	case pb.HandType_HAND_BOMB_7:
		return 4
	case pb.HandType_HAND_BOMB_8:
		return 5
	case pb.HandType_HAND_HEAVEN_ROCKET:
		return 6
	default:
		return 0
	}
}

// ClassifyTwoDeck evaluates any valid 4-player 108-card (two-deck) combination, including
// 4..8-card bombs, Pair of Small/Big Jokers, and 4-Joker Heaven Rocket (天王炸).
func ClassifyTwoDeck(cards []uint32) Evaluation {
	n := len(cards)
	if n == 0 {
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	}
	var counts [15]int
	seen := make(map[uint32]bool, n)
	for _, c := range cards {
		if c >= TwoDeckSize || seen[c] {
			return Evaluation{Type: pb.HandType_HAND_INVALID}
		}
		seen[c] = true
		counts[Rank(c)]++
	}

	// 4-Joker Heaven Rocket (天王炸: 2 Small Jokers + 2 Big Jokers)
	if n == 4 && counts[13] == 2 && counts[14] == 2 {
		return Evaluation{Type: pb.HandType_HAND_HEAVEN_ROCKET, MainRank: 14, SeqLen: 1, Count: 4}
	}

	distinct := 0
	onlyRank := -1
	for r := 0; r < 15; r++ {
		if counts[r] > 0 {
			distinct++
			onlyRank = r
		}
	}

	// Homogeneous sets: Single, Pair (incl. Pair of Small/Big Jokers), Triple, and 4..8 Bombs!
	if distinct == 1 {
		switch n {
		case 1:
			return Evaluation{Type: pb.HandType_HAND_SINGLE, MainRank: onlyRank, SeqLen: 1, Count: 1}
		case 2:
			return Evaluation{Type: pb.HandType_HAND_PAIR, MainRank: onlyRank, SeqLen: 1, Count: 2}
		case 3:
			if onlyRank < 13 {
				return Evaluation{Type: pb.HandType_HAND_TRIPLE, MainRank: onlyRank, SeqLen: 1, Count: 3}
			}
		case 4:
			if onlyRank < 13 {
				return Evaluation{Type: pb.HandType_HAND_BOMB, MainRank: onlyRank, SeqLen: 1, Count: 4}
			}
		case 5:
			if onlyRank < 13 {
				return Evaluation{Type: pb.HandType_HAND_BOMB_5, MainRank: onlyRank, SeqLen: 1, Count: 5}
			}
		case 6:
			if onlyRank < 13 {
				return Evaluation{Type: pb.HandType_HAND_BOMB_6, MainRank: onlyRank, SeqLen: 1, Count: 6}
			}
		case 7:
			if onlyRank < 13 {
				return Evaluation{Type: pb.HandType_HAND_BOMB_7, MainRank: onlyRank, SeqLen: 1, Count: 7}
			}
		case 8:
			if onlyRank < 13 {
				return Evaluation{Type: pb.HandType_HAND_BOMB_8, MainRank: onlyRank, SeqLen: 1, Count: 8}
			}
		}
		return Evaluation{Type: pb.HandType_HAND_INVALID}
	}

	// Triple + Single (n == 4) and Triple + Pair (n == 5)
	if n == 4 {
		for r := 12; r >= 0; r-- {
			if counts[r] == 3 {
				return Evaluation{Type: pb.HandType_HAND_TRIPLE_SINGLE, MainRank: r, SeqLen: 1, Count: 4}
			}
		}
	}
	if n == 5 {
		tripleR, pairR := -1, -1
		for r := 0; r < 15; r++ {
			if counts[r] == 3 && r < 13 {
				tripleR = r
			} else if counts[r] == 2 {
				pairR = r
			}
		}
		if tripleR >= 0 && pairR >= 0 {
			return Evaluation{Type: pb.HandType_HAND_TRIPLE_PAIR, MainRank: tripleR, SeqLen: 1, Count: 5}
		}
	}

	// Straight (n >= 5, all count==1, max rank <= A, consecutive)
	if n >= 5 && n <= 12 && counts[12] == 0 && counts[13] == 0 && counts[14] == 0 {
		var seq []int
		allOne := true
		for r := 0; r <= 11; r++ {
			if counts[r] == 1 {
				seq = append(seq, r)
			} else if counts[r] > 1 {
				allOne = false
				break
			}
		}
		if allOne && len(seq) == n && isConsecutive(seq) {
			return Evaluation{Type: pb.HandType_HAND_STRAIGHT, MainRank: seq[0], SeqLen: n, Count: n}
		}
	}

	// Double Straight (n >= 6, even, all count==2, max rank <= A, consecutive)
	if n >= 6 && n%2 == 0 && counts[12] == 0 && counts[13] == 0 && counts[14] == 0 {
		var seq []int
		allTwo := true
		for r := 0; r <= 11; r++ {
			if counts[r] == 2 {
				seq = append(seq, r)
			} else if counts[r] != 0 {
				allTwo = false
				break
			}
		}
		if allTwo && len(seq) == n/2 && isConsecutive(seq) {
			return Evaluation{Type: pb.HandType_HAND_DOUBLE_STRAIGHT, MainRank: seq[0], SeqLen: len(seq), Count: n}
		}
	}

	// Pure Airplane (n >= 6, n%3 == 0, all count==3, max rank <= A, consecutive)
	if n >= 6 && n%3 == 0 && counts[12] == 0 && counts[13] == 0 && counts[14] == 0 {
		var seq []int
		allThree := true
		for r := 0; r <= 11; r++ {
			if counts[r] == 3 {
				seq = append(seq, r)
			} else if counts[r] != 0 {
				allThree = false
				break
			}
		}
		if allThree && len(seq) == n/3 && isConsecutive(seq) {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE, MainRank: seq[0], SeqLen: len(seq), Count: n}
		}
	}

	// Airplane + k singles (n >= 8, n%4 == 0)
	if n >= 8 && n%4 == 0 {
		k := n / 4
		if start, ok := findHighestTripleRun(&counts, k); ok {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE_SINGLES, MainRank: start, SeqLen: k, Count: n}
		}
	}

	// Airplane + k pairs (n >= 10, n%5 == 0)
	if n >= 10 && n%5 == 0 {
		k := n / 5
		if start, ok := findHighestTripleRunWithPairsTwoDeck(&counts, k); ok {
			return Evaluation{Type: pb.HandType_HAND_AIRPLANE_PAIRS, MainRank: start, SeqLen: k, Count: n}
		}
	}

	// Four + 2 Singles (n == 6) & Four + 2 Pairs (n == 8)
	if n == 6 {
		for r := 12; r >= 0; r-- {
			if counts[r] == 4 {
				return Evaluation{Type: pb.HandType_HAND_FOUR_TWO_SINGLES, MainRank: r, SeqLen: 1, Count: 6}
			}
		}
	}
	if n == 8 {
		for r := 12; r >= 0; r-- {
			if counts[r] < 4 {
				continue
			}
			remPairs := 0
			ok := true
			for kr := 0; kr < 15; kr++ {
				rem := counts[kr]
				if kr == r {
					rem -= 4
				}
				if rem == 0 {
					continue
				}
				if rem%2 != 0 {
					ok = false
					break
				}
				remPairs += rem / 2
			}
			if ok && remPairs == 2 {
				return Evaluation{Type: pb.HandType_HAND_FOUR_TWO_PAIRS, MainRank: r, SeqLen: 1, Count: 8}
			}
		}
	}

	return Evaluation{Type: pb.HandType_HAND_INVALID}
}

func findHighestTripleRunWithPairsTwoDeck(counts *[15]int, k int) (int, bool) {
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
			if rem%2 != 0 {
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

// CanBeatTwoDeck enforces exact 4-player two-deck comparison rules:
// 4-Bomb < 5-Bomb < 6-Bomb < 7-Bomb < 8-Bomb < 4-Joker Heaven Rocket.
func CanBeatTwoDeck(prev, next Evaluation) bool {
	if next.Type == pb.HandType_HAND_INVALID || next.Type == pb.HandType_HAND_PASS {
		return false
	}
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		return true
	}
	pTier := TwoDeckBombTier(prev.Type)
	nTier := TwoDeckBombTier(next.Type)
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

// FindHintsTwoDeck returns legal beating plays (or free-lead plays) for 4-player 108-card mode.
func FindHintsTwoDeck(hand []uint32, prev Evaluation) [][]uint32 {
	if len(hand) == 0 {
		return nil
	}
	sorted := append([]uint32(nil), hand...)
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
		if ClassifyTwoDeck(sorted).Type != pb.HandType_HAND_INVALID {
			hints = append(hints, sorted)
		}
		for r := 0; r < 13; r++ {
			if len(byRank[r]) == 3 {
				// Triple + smallest pair if available
				for pr := 0; pr < 15; pr++ {
					if pr != r && len(byRank[pr]) == 2 {
						hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[pr][0], byRank[pr][1]})
						break
					}
				}
				hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2]})
				break
			}
		}
		for r := 0; r < 15; r++ {
			if len(byRank[r]) == 2 {
				hints = append(hints, []uint32{byRank[r][0], byRank[r][1]})
				break
			}
		}
		hints = append(hints, []uint32{sorted[0]})
		return hints
	}

	if prev.Type == pb.HandType_HAND_HEAVEN_ROCKET {
		return nil
	}

	pBomb := TwoDeckBombTier(prev.Type)
	if pBomb == 0 {
		switch prev.Type {
		case pb.HandType_HAND_SINGLE:
			for r := prev.MainRank + 1; r < 15; r++ {
				if len(byRank[r]) >= 1 {
					hints = append(hints, []uint32{byRank[r][0]})
				}
			}
		case pb.HandType_HAND_PAIR:
			for r := prev.MainRank + 1; r < 15; r++ {
				if len(byRank[r]) >= 2 {
					hints = append(hints, []uint32{byRank[r][0], byRank[r][1]})
				}
			}
		case pb.HandType_HAND_TRIPLE:
			for r := prev.MainRank + 1; r < 13; r++ {
				if len(byRank[r]) >= 3 {
					hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2]})
				}
			}
		case pb.HandType_HAND_TRIPLE_SINGLE:
			for r := prev.MainRank + 1; r < 13; r++ {
				if len(byRank[r]) < 3 {
					continue
				}
				for kr := 0; kr < 15; kr++ {
					if kr != r && len(byRank[kr]) >= 1 {
						hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0]})
						break
					}
				}
			}
		case pb.HandType_HAND_TRIPLE_PAIR:
			for r := prev.MainRank + 1; r < 13; r++ {
				if len(byRank[r]) < 3 {
					continue
				}
				for kr := 0; kr < 15; kr++ {
					if kr != r && len(byRank[kr]) >= 2 {
						hints = append(hints, []uint32{byRank[r][0], byRank[r][1], byRank[r][2], byRank[kr][0], byRank[kr][1]})
						break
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
		}
	}

	// Escalating bombs: 4, 5, 6, 7, 8 of a kind
	for bombLen := 4; bombLen <= 8; bombLen++ {
		tier := bombLen - 3
		if tier < pBomb {
			continue
		}
		minRank := 0
		if tier == pBomb {
			minRank = prev.MainRank + 1
		}
		for r := minRank; r < 13; r++ {
			if len(byRank[r]) >= bombLen {
				hints = append(hints, append([]uint32(nil), byRank[r][:bombLen]...))
			}
		}
	}

	// 4-Joker Heaven Rocket (天王炸)
	if len(byRank[13]) == 2 && len(byRank[14]) == 2 {
		hints = append(hints, []uint32{byRank[13][0], byRank[13][1], byRank[14][0], byRank[14][1]})
	}

	return hints
}

func FindAutoPlayTwoDeck(hand []uint32, prev Evaluation) ([]uint32, bool) {
	if ev := ClassifyTwoDeck(hand); ev.Type != pb.HandType_HAND_INVALID && CanBeatTwoDeck(prev, ev) {
		cp := append([]uint32(nil), hand...)
		SortCardsDesc(cp)
		return cp, false
	}
	hints := FindHintsTwoDeck(hand, prev)
	if len(hints) == 0 {
		return nil, true
	}
	if prev.Type == pb.HandType_HAND_INVALID || prev.Type == pb.HandType_HAND_PASS {
		for _, h := range hints {
			if TwoDeckBombTier(ClassifyTwoDeck(h).Type) == 0 {
				return h, false
			}
		}
	}
	return hints[0], false
}
