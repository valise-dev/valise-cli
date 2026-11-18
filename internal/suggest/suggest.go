// Package suggest finds the name a user most likely meant when they
// misspell one, for "did you mean" hints.
package suggest

// MaxDistance is the largest edit distance for a suggestion.
const MaxDistance = 2

// Closest returns the candidate nearest to name within MaxDistance edits;
// ties go to the first candidate. It returns false when no candidate is close
// enough.
func Closest(name string, candidates []string) (string, bool) {
	best, bestDist := "", MaxDistance+1
	for _, c := range candidates {
		if dist := levenshtein(name, c); dist < bestDist {
			best, bestDist = c, dist
		}
	}
	return best, best != ""
}

// levenshtein returns the edit distance between a and b, counted in runes.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
