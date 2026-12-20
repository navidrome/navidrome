package str

import "unicode/utf8"

// Similarity returns the Jaro-Winkler similarity of two strings, from 0.0 to 1.0.
// Each rune weighs its UTF-8 length, so a short CJK title still matches itself with a Latin suffix: "夜曲 (live)".
func Similarity(a, b string) float64 {
	if a == b {
		return 1.0
	}
	if len(a) == 0 || len(b) == 0 {
		return 0.0
	}
	return jaroWinkler([]rune(a), []rune(b))
}

// jaroWinkler raises the Jaro similarity of strings that start with the same letters.
func jaroWinkler(a, b []rune) float64 {
	const (
		boostThreshold = 0.7
		boostFactor    = 0.1
		maxPrefixBytes = 4
	)
	score := jaro(a, b)
	if score <= boostThreshold {
		return score
	}
	common := 0
	for common < min(len(a), len(b), maxPrefixBytes) && a[common] == b[common] {
		common++
	}
	prefix := min(maxPrefixBytes, utf8Len(a[:common]))
	return score + boostFactor*float64(prefix)*(1-score)
}

// jaro returns the Jaro similarity of two non-empty strings.
func jaro(a, b []rune) float64 {
	window := max(0, max(len(a), len(b))/2-1)
	matchedB := make([]bool, len(b))
	matchesA := make([]rune, 0, len(a))
	for i, r := range a {
		for j := max(0, i-window); j < min(len(b), i+window+1); j++ {
			if !matchedB[j] && b[j] == r {
				matchedB[j] = true
				matchesA = append(matchesA, r)
				break
			}
		}
	}
	if len(matchesA) == 0 {
		return 0
	}

	outOfOrder, k := 0, 0
	for j, r := range b {
		if !matchedB[j] {
			continue
		}
		if matchesA[k] != r {
			outOfOrder += utf8.RuneLen(r)
		}
		k++
	}
	// Two matched letters in a different order in b make one transposition.
	matches, transpositions := float64(utf8Len(matchesA)), float64(outOfOrder/2)
	return (matches/float64(utf8Len(a)) + matches/float64(utf8Len(b)) + (matches-transpositions)/matches) / 3
}

func utf8Len(runes []rune) int {
	n := 0
	for _, r := range runes {
		n += utf8.RuneLen(r)
	}
	return n
}
