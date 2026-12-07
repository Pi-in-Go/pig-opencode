package pigopencode

import (
	"math"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// fuzzysortSingle ports fuzzysort v3.1.0's exact algorithm and normalizeScore
// (fuzzysort.js:267-271, 361-588, 591-651) so DialogSelect, CommandPalette,
// and autocomplete produce identical rankings and threshold cutoffs to upstream OpenCode v2.4.3.
func fuzzysortSingle(search, target string) (float64, bool) {
	score, _, ok := fuzzysortSingleDetail(search, target)
	return score, ok
}

// fuzzysortSingleDetail returns the normalized score in (0, 1], sorted highlight rune indexes,
// and whether target matched search. Matches fuzzysort.single(search, target) v3.1.0.
func fuzzysortSingleDetail(search, target string) (float64, []int, bool) {
	search = strings.TrimSpace(search)
	if search == "" || target == "" {
		return 0, nil, false
	}
	tClean := fuzzysortRemoveAccents(target)
	tOrig := []rune(tClean)
	tCodes := []rune(strings.ToLower(tClean))
	nextBeg := fuzzysortNextBeginningIndexes(tOrig)

	if strings.ContainsRune(search, ' ') {
		parts := strings.Fields(search)
		if len(parts) > 1 {
			seen := make(map[string]bool, len(parts))
			var distinct []string
			for _, p := range parts {
				if !seen[p] {
					seen[p] = true
					distinct = append(distinct, p)
				}
			}
			// Port of algorithmSpaces (fuzzysort.js:500-588).
			workingBeg := append([]int(nil), nextBeg...)
			totalRaw := 0.0
			firstSeenLast := 0
			seenIdx := make(map[int]struct{})
			for i, tok := range distinct {
				raw, idxs, ok := fuzzysortRawPrepared(fuzzysortRemoveAccents(tok), tCodes, workingBeg)
				if !ok {
					return 0, nil, false
				}
				if i < len(distinct)-1 && len(idxs) > 0 {
					consec := true
					for k := 0; k < len(idxs)-1; k++ {
						if idxs[k+1]-idxs[k] != 1 {
							consec = false
							break
						}
					}
					if consec {
						newBeg := idxs[len(idxs)-1] + 1
						if newBeg-1 >= 0 && newBeg-1 < len(workingBeg) {
							toReplace := workingBeg[newBeg-1]
							for k := newBeg - 1; k >= 0; k-- {
								if workingBeg[k] != toReplace {
									break
								}
								workingBeg[k] = newBeg
							}
						}
					}
				}
				totalRaw += raw / float64(len(distinct))
				if len(idxs) > 0 {
					if idxs[0] < firstSeenLast {
						totalRaw -= float64(firstSeenLast-idxs[0]) * 2
					}
					firstSeenLast = idxs[0]
					for _, idx := range idxs {
						seenIdx[idx] = struct{}{}
					}
				}
			}
			if wholeRaw, wholeIdxs, ok := fuzzysortRawPrepared(fuzzysortRemoveAccents(search), tCodes, nextBeg); ok && wholeRaw > totalRaw {
				sort.Ints(wholeIdxs)
				return fuzzysortNormalize(wholeRaw), wholeIdxs, true
			}
			merged := make([]int, 0, len(seenIdx))
			for idx := range seenIdx {
				merged = append(merged, idx)
			}
			sort.Ints(merged)
			return fuzzysortNormalize(totalRaw), merged, true
		}
	}

	raw, idxs, ok := fuzzysortRawPrepared(fuzzysortRemoveAccents(search), tCodes, nextBeg)
	if !ok {
		return 0, nil, false
	}
	sort.Ints(idxs)
	return fuzzysortNormalize(raw), idxs, true
}

// fuzzysortRemoveAccents mirrors fuzzysort.js:591:
// str.replace(/\p{Script=Latin}+/gu, match => match.normalize('NFD')).replace(/[\u0300-\u036f]/g, ”)
func fuzzysortRemoveAccents(s string) string {
	hasNonASCII := false
	for i := range len(s) {
		if s[i] >= 0x80 {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	runes := []rune(s)
	for i := 0; i < len(runes); {
		if unicode.Is(unicode.Latin, runes[i]) {
			j := i + 1
			for j < len(runes) && unicode.Is(unicode.Latin, runes[j]) {
				j++
			}
			decomposed := norm.NFD.String(string(runes[i:j]))
			for _, r := range decomposed {
				if r >= 0x0300 && r <= 0x036f {
					continue
				}
				b.WriteRune(r)
			}
			i = j
		} else {
			r := runes[i]
			if !(r >= 0x0300 && r <= 0x036f) {
				b.WriteRune(r)
			}
			i++
		}
	}
	return b.String()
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

func fuzzysortRawPrepared(search string, tCodes []rune, nextBeg []int) (rawScore float64, indexes []int, ok bool) {
	sCodes := []rune(strings.ToLower(search))
	searchLen := len(sCodes)
	targetLen := len(tCodes)
	if searchLen == 0 || targetLen == 0 || searchLen > targetLen {
		return math.Inf(-1), nil, false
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
		return math.Inf(-1), nil, false
	}

	// 2. Strict match (consecutive or beginning characters).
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
	outIdx := make([]int, len(best))
	copy(outIdx, best)
	return calculateScore(best), outIdx, true
}
