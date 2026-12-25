package contract

// EditDistance is how far apart two short names are, counted in single-letter
// insertions, deletions and substitutions.
//
// A transcriber changes or drops letters in a name ("DEANS4" as "DENDS4"), so
// matching a heard name against a published one has to allow for it. Whether
// two names are the same is the caller's decision, and only letters may be
// matched this way: a number that differs is never close.
func EditDistance(a, b string) int {
	previous := []int{0}
	for j := range len(b) {
		previous = append(previous, j+1)
	}
	for i := 1; i <= len(a); i++ {
		current := make([]int, len(previous))
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous = current
	}
	return previous[len(b)]
}
