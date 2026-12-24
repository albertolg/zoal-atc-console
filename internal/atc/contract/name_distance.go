package contract

// EditDistance is how far apart two short names are, as a recogniser wrote
// them down.
//
// A transcriber renders "DEANS4" as "DENDS4", spells a callsign out in
// phonetics, and drops a letter out of a SID name, so every seat that matches a
// heard name against a published one has to allow for it: readback's names and
// its procedures, and delivery's search through a field's departure
// procedures. Each held its own copy of this until they were pulled together
// here, where a mechanic every seat repeats belongs.
//
// It counts single-letter insertions, deletions and substitutions, so the
// allowance a caller makes is measured in letters. Nothing here decides whether
// two names are the same name: that stays with the caller, and only ever over
// letters, because a number that differs is never close.
func EditDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current := make([]int, len(b)+1)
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
