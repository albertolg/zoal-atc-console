package fleet

import (
	"hash/fnv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Stand spacing. A stand is somewhere to park only where the aircraft's wing
// clears every wing already parked: half of each span and a margin between
// the tips (ICAO Annex 14 3.13.6 asks 7.5 m between an aircraft on a stand
// and another for code C and above). The field publishes alternatives on one
// spot — at Toronto Ramp H16 for a heavy and H16A and H16B for two
// narrow-bodies in its place — and taking them in the order the file lists
// them parked a 777, a 737 and two regional jets through one another (#1065,
// #1068).
const (
	wingtipClearM = 7.5
	// defaultSpanM is the span assumed of a type nobody publishes: a
	// narrow-body's, the commonest airliner at a stand.
	defaultSpanM = 36.0
)

// standNeed is what an aircraft needs of a stand.
type standNeed struct {
	letter, class string
	spanM         float64
}

// parkedAircraft is an aircraft standing somewhere, and how wide it is.
type parkedAircraft struct {
	at       motion.Point
	spanM    float64
	icaoType string
}

// freeStand is the stand a departure is put on, nil where none will do.
//
// It has to fit: wide enough for the code letter, for the kind of aircraft
// where the field says which, and with its wing clear of every aircraft on
// the ground there and every stand already given. Of those it prefers what an
// airliner would be given — a gate over a ramp, a tie-down or a hangar, and
// the smallest gate it fits so a heavy's gate is not spent on a regional jet
// — and among equals it picks by the flight, so the day's departures are
// spread across the terminal rather than parked in the order the file lists
// its stands. In file order every departure went to the first ramp, side by
// side (#1068).
func freeStand(stands []navdata.Stand, taken map[string]bool, parked []parkedAircraft, need standNeed, seed string) *navdata.Stand {
	if need.spanM <= 0 {
		need.spanM = defaultSpanM
	}
	widths := map[string]float64{}
	for _, stand := range stands {
		widths[stand.Name] = spanOfWidth(stand.Width)
	}
	hasRoom := func(candidate navdata.Stand) bool {
		at := motion.At(candidate.LatitudeDeg, candidate.LongitudeDeg)
		apart := func(other motion.Point, spanM float64) bool {
			return motion.DistanceNM(at, other)*motion.MetresPerNM >= (need.spanM+spanM)/2+wingtipClearM
		}
		for _, other := range stands {
			if taken[other.Name] && !apart(motion.At(other.LatitudeDeg, other.LongitudeDeg), widths[other.Name]) {
				return false
			}
		}
		for _, a := range parked {
			if !apart(a.at, a.spanM) {
				return false
			}
		}
		return true
	}
	best, bestRank := -1, standRank{}
	for i, candidate := range stands {
		if taken[candidate.Name] || !fitsStand(candidate.Width, need.letter) || !takesClass(candidate.Classes, need) || !hasRoom(candidate) {
			continue
		}
		rank := rankStand(candidate, need, seed)
		if best < 0 || rank.before(bestRank) {
			best, bestRank = i, rank
		}
	}
	if best < 0 {
		return nil
	}
	return &stands[best]
}

// standRank orders the stands a departure fits, first first.
type standRank struct {
	notGate, otherUse bool
	// excess is how many code letters wider the stand is than the aircraft;
	// unpublished is wider than any.
	excess int
	spread uint64
}

func (r *standRank) before(o standRank) bool {
	switch {
	case r.notGate != o.notGate:
		return !r.notGate
	case r.otherUse != o.otherUse:
		return !r.otherUse
	case r.excess != o.excess:
		return r.excess < o.excess
	}
	return r.spread < o.spread
}

func rankStand(stand navdata.Stand, need standNeed, seed string) standRank {
	rank := standRank{
		notGate:  !strings.EqualFold(stand.Kind, "gate"),
		otherUse: stand.Operation != "" && stand.Operation != "airline",
		excess:   unpublishedExcess,
	}
	have, want := widthRank(stand.Width), widthRank(need.letter)
	if have > 0 && want > 0 {
		rank.excess = have - want
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed + "|" + stand.Name))
	rank.spread = h.Sum64()
	return rank
}

// unpublishedExcess ranks a stand that publishes no width after every one
// that does: it may fit, and a stand known to fit comes first.
const unpublishedExcess = 10

// widthRank orders ICAO code letters; zero is unpublished.
func widthRank(letter string) int {
	letter = strings.ToUpper(strings.TrimSpace(letter))
	if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'F' {
		return 0
	}
	return int(letter[0]-'A') + 1
}

// spanOfWidth is the widest span a stand of the code letter takes (Annex 14
// Table 1-1), the defaultSpanM where none is published: the room the stand is
// kept for, whether or not its aircraft has arrived.
func spanOfWidth(letter string) float64 {
	switch widthRank(letter) {
	case 1:
		return 15
	case 2:
		return 24
	case 3:
		return 36
	case 4:
		return 52
	case 5:
		return 65
	case 6:
		return 80
	}
	return defaultSpanM
}

// takesClass is whether a stand whose field publishes the kinds of aircraft
// it takes takes this one. A heavy jet is "heavy" as much as it is "jets".
func takesClass(classes []string, need standNeed) bool {
	if len(classes) == 0 || need.class == "" {
		return true
	}
	for _, class := range classes {
		if strings.EqualFold(class, need.class) || (strings.EqualFold(class, "heavy") && widthRank(need.letter) >= widthRank("E")) {
			return true
		}
	}
	return false
}

// fitsStand is whether an aircraft of the code letter fits a stand of the
// width; either unknown fits.
func fitsStand(width, letter string) bool {
	if width == "" || letter == "" {
		return true
	}
	return strings.ToUpper(width) >= strings.ToUpper(letter)
}

// chooseStand is the stand named, or with no name the first one no aircraft
// is standing on.
func chooseStand(stands []navdata.Stand, name string, occupied func(motion.Point) bool) (navdata.Stand, bool) {
	name = strings.TrimSpace(name)
	for _, stand := range stands {
		if name != "" {
			if strings.EqualFold(stand.Name, name) {
				return stand, true
			}
			continue
		}
		if occupied == nil || !occupied(motion.At(stand.LatitudeDeg, stand.LongitudeDeg)) {
			return stand, true
		}
	}
	return navdata.Stand{}, false
}
