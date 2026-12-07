package frontend

import (
	"math"
	"strings"
)

// fuzzysortSingle ports fuzzysort v3.1.0's exact algorithm and normalizeScore
// (fuzzysort.js:267-271, 361-499, 619-651) so DialogSelect and CommandPalette
// produce identical rankings and threshold cutoffs to upstream OpenCode v2.4.3.
func fuzzysortSingle(search, target string) (float64, bool) {
	search = strings.TrimSpace(search)
	if search == "" {
		return 1.0, true
	}
	if target == "" {
		return 0, false
	}
	if strings.ContainsRune(search, ' ') {
		parts := strings.Fields(search)
		if len(parts) > 1 {
			// Port of algorithmSpaces: average raw score across distinct tokens,
			// with order penalty, or whole-string substring match if better.
			seen := make(map[string]bool, len(parts))
			var distinct []string
			for _, p := range parts {
				if !seen[p] {
					seen[p] = true
					distinct = append(distinct, p)
				}
			}
			totalRaw := 0.0
			firstSeenLast := 0
			for _, tok := range distinct {
				raw, firstIdx, ok := fuzzysortRaw(tok, target)
				if !ok {
					return 0, false
				}
				totalRaw += raw / float64(len(distinct))
				if firstIdx < firstSeenLast {
					totalRaw -= float64(firstSeenLast-firstIdx) * 2
				}
				firstSeenLast = firstIdx
			}
			if wholeRaw, _, ok := fuzzysortRaw(search, target); ok && wholeRaw > totalRaw {
				totalRaw = wholeRaw
			}
			return fuzzysortNormalize(totalRaw), true
		}
	}
	raw, _, ok := fuzzysortRaw(search, target)
	if !ok {
		return 0, false
	}
	return fuzzysortNormalize(raw), true
}

func fuzzysortNormalize(score float64) float64 {
	if math.IsInf(score, -1) {
		return 0
	}
	if score > 1 {
		return score
	}
	return math.Exp((math.Pow(-score+1, 0.04307) - 1) * -2)
}

func fuzzysortBeginningIndexes(target []rune) []int {
	targetLen := len(target)
	out := make([]int, 0, targetLen)
	wasUpper := false
	wasAlphanum := false
	for i := range targetLen {
		c := target[i]
		isUpper := c >= 'A' && c <= 'Z'
		isAlphanum := isUpper || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		isBeginning := (isUpper && !wasUpper) || !wasAlphanum || !isAlphanum
		wasUpper = isUpper
		wasAlphanum = isAlphanum
		if isBeginning {
			out = append(out, i)
		}
	}
	return out
}

func fuzzysortNextBeginningIndexes(target []rune) []int {
	targetLen := len(target)
	beg := fuzzysortBeginningIndexes(target)
	next := make([]int, targetLen)
	if len(beg) == 0 {
		for i := range targetLen {
			next[i] = targetLen
		}
		return next
	}
	lastIsBeg := beg[0]
	lastIdx := 0
	for i := range targetLen {
		if lastIsBeg > i {
			next[i] = lastIsBeg
		} else {
			lastIdx++
			if lastIdx < len(beg) {
				lastIsBeg = beg[lastIdx]
				next[i] = lastIsBeg
			} else {
				lastIsBeg = targetLen
				next[i] = targetLen
			}
		}
	}
	return next
}

func fuzzysortRaw(search, target string) (rawScore float64, firstMatch int, ok bool) {
	searchLower := strings.ToLower(search)
	targetLower := strings.ToLower(target)
	sCodes := []rune(searchLower)
	tCodes := []rune(targetLower)
	tOrig := []rune(target)
	searchLen := len(sCodes)
	targetLen := len(tCodes)
	if searchLen == 0 || targetLen == 0 || searchLen > targetLen {
		return math.Inf(-1), 0, false
	}

	// 1. Simple sequential match.
	matchesSimple := make([]int, 0, searchLen)
	si := 0
	for ti := range targetLen {
		if tCodes[ti] == sCodes[si] {
			matchesSimple = append(matchesSimple, ti)
			si++
			if si == searchLen {
				break
			}
		}
	}
	if si < searchLen {
		return math.Inf(-1), 0, false
	}

	// 2. Strict match (consecutive or beginning characters).
	nextBeg := fuzzysortNextBeginningIndexes(tOrig)
	matchesStrict := make([]int, 0, searchLen)
	si = 0
	ti := 0
	if matchesSimple[0] != 0 {
		ti = nextBeg[matchesSimple[0]-1]
	}
	successStrict := false
	backtrackCount := 0
	if ti != targetLen {
		for {
			if ti >= targetLen {
				if si <= 0 {
					break
				}
				backtrackCount++
				if backtrackCount > 200 {
					break
				}
				si--
				lastMatch := matchesStrict[len(matchesStrict)-1]
				matchesStrict = matchesStrict[:len(matchesStrict)-1]
				ti = nextBeg[lastMatch]
			} else {
				if sCodes[si] == tCodes[ti] {
					matchesStrict = append(matchesStrict, ti)
					si++
					if si == searchLen {
						successStrict = true
						break
					}
					ti++
				} else {
					ti = nextBeg[ti]
				}
			}
		}
	}

	// 3. Substring check (rune-based).
	substringIdx := -1
	if searchLen > 1 {
		for start := matchesSimple[0]; start <= targetLen-searchLen; start++ {
			match := true
			for k := range searchLen {
				if tCodes[start+k] != sCodes[k] {
					match = false
					break
				}
			}
			if match {
				substringIdx = start
				break
			}
		}
	}
	isSubstring := substringIdx >= 0
	isSubstringBeginning := isSubstring && (substringIdx == 0 || nextBeg[substringIdx-1] == substringIdx)

	if isSubstring && !isSubstringBeginning {
		for i := 0; i < targetLen; i = nextBeg[i] {
			if i <= substringIdx {
				continue
			}
			if i+searchLen > targetLen {
				break
			}
			match := true
			for k := range searchLen {
				if sCodes[k] != tCodes[i+k] {
					match = false
					break
				}
			}
			if match {
				substringIdx = i
				isSubstringBeginning = true
				break
			}
		}
	}

	calculateScore := func(matches []int) float64 {
		score := 0.0
		extraMatchGroupCount := 0
		for i := 1; i < searchLen; i++ {
			if matches[i]-matches[i-1] != 1 {
				score -= float64(matches[i])
				extraMatchGroupCount++
			}
		}
		unmatchedDistance := matches[searchLen-1] - matches[0] - (searchLen - 1)
		score -= float64((12 + unmatchedDistance) * extraMatchGroupCount)
		if matches[0] != 0 {
			score -= float64(matches[0]*matches[0]) * 0.2
		}
		if !successStrict {
			score *= 1000
		} else {
			uniqueBeg := 1
			for i := nextBeg[0]; i < targetLen; i = nextBeg[i] {
				uniqueBeg++
			}
			if uniqueBeg > 24 {
				score *= float64((uniqueBeg - 24) * 10)
			}
		}
		score -= float64(targetLen-searchLen) / 2.0
		if isSubstring {
			score /= float64(1 + searchLen*searchLen)
		}
		if isSubstringBeginning {
			score /= float64(1 + searchLen*searchLen)
		}
		score -= float64(targetLen-searchLen) / 2.0
		return score
	}

	var best []int
	if !successStrict {
		if isSubstring {
			for i := range searchLen {
				matchesSimple[i] = substringIdx + i
			}
		}
		best = matchesSimple
	} else {
		if isSubstringBeginning {
			for i := range searchLen {
				matchesSimple[i] = substringIdx + i
			}
			best = matchesSimple
		} else {
			best = matchesStrict
		}
	}
	return calculateScore(best), best[0], true
}
