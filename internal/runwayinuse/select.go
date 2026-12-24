package runwayinuse

import (
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Choice is a runway and why it was chosen.
type Choice struct {
	// Ident is the end in use, "07" rather than "07/25".
	Ident        string  `json:"ident"`
	HeadwindKts  float64 `json:"headwind_kts"`
	CrosswindKts float64 `json:"crosswind_kts"`
	// Flow names the authored configuration this came from, when one applied.
	Flow string `json:"flow,omitempty"`
	// Reason is why this end and not the other, for an operator reading a log.
	Reason string `json:"reason"`
}

// Select decides which runway an airport is using.
//
// The airport's own authored flows come first, because they encode what the
// facility actually does: which runway is preferred in which wind, and the
// local reasons that have nothing to do with the wind at all. Only when no flow
// matches does this fall back to arithmetic on the wind, which is what a
// controller does when the book does not cover the day.
//
// A calm or variable wind has no direction to choose from, and is the day the
// field's preferred configuration exists for: the first flow it publishes that
// admits the wind's speed. Montreal reporting VRB02KT chose nothing at all
// before this, so Delivery cleared without a departure procedure and Departure
// had nothing to turn the aircraft onto. Where no flow applies, the same wind
// takes a stable choice rather than none.
//
// It returns nothing rather than a guess when there is no observation and no
// flow applies. A runway nobody chose is better than a runway chosen from no
// information, because the pilot will read it back and act on it.
//
// preferred ranks the ends of the longest runway when the wind is too light to
// choose: it maps a runway end, as contract.NormalizeRunway writes it, to how
// strongly its approaches recommend it (ApproachPreference). Nil ranks them by
// name alone.
func Select(observation contract.Observation, found bool, flows []navdata.Flow, runways []contract.Runway, preferred map[string]int) (Choice, bool) {
	ends := endsOf(runways)
	if len(ends) == 0 {
		return Choice{}, false
	}
	wind := observation.Wind
	if !found {
		wind = contract.Wind{}
	}

	if flow, matched := matchFlow(flows, wind, found); matched {
		reason := "airport flow " + flow.Name
		if wind.Calm || wind.Variable {
			reason += ", the field's first in a wind with no direction"
		}
		for _, candidate := range flow.Runways {
			for _, end := range ends {
				if sameEnd(end.ident, candidate.Runway) {
					return Choice{
						Ident: end.ident, Flow: flow.Name,
						HeadwindKts:  wind.HeadwindOn(end.headingDeg),
						CrosswindKts: wind.CrosswindOn(end.headingDeg),
						Reason:       reason,
					}, true
				}
			}
		}
	}

	if found && (wind.Calm || wind.Variable || (wind.Known() && wind.SpeedKts < calmWindKts)) {
		// Below five knots the wind does not choose the runway: the facility's
		// calm wind runway is used (FAA JO 7110.65 3-5-1), and a field that
		// authors no flow has not named one. The longest runway is: every
		// aircraft that can land at the field can land on it, and it is the
		// one its instrument approaches are built for. Before this the choice
		// was the alphabetically first end, which at Moose Jaw is 03, a
		// kilometre of pavement with no instrument approach, beside two
		// runways of 2.2 and 2.6 km with ILS approaches at each end.
		end := calmWindEnd(ends, preferred)
		reason := "calm wind, longest runway"
		if !wind.Calm && !wind.Variable {
			reason = "light wind, longest runway"
		}
		return Choice{
			Ident: end.ident, HeadwindKts: wind.HeadwindOn(end.headingDeg),
			CrosswindKts: wind.CrosswindOn(end.headingDeg), Reason: reason,
		}, true
	}
	if !wind.Known() {
		return Choice{}, false
	}

	best, bestHeadwind, chosen := ends[0], math.Inf(-1), false
	for _, end := range ends {
		headwind := wind.HeadwindOn(end.headingDeg)
		// Ties break on the name so two consoles reading one observation
		// choose the same end.
		if headwind > bestHeadwind || (headwind == bestHeadwind && end.ident < best.ident) {
			best, bestHeadwind, chosen = end, headwind, true
		}
	}
	if !chosen {
		return Choice{}, false
	}
	return Choice{
		Ident: best.ident, HeadwindKts: bestHeadwind,
		CrosswindKts: wind.CrosswindOn(best.headingDeg),
		Reason:       "most into wind",
	}, true
}

// calmWindKts is the wind below which the runway is not chosen by it
// (FAA JO 7110.65 3-5-1).
const calmWindKts = 5

// calmWindEnd is the field's calm wind runway: the end of its longest runway
// its approaches recommend most, and the first by name where they do not
// choose. What little wind there is has no say. It used to: the end more into
// it was taken, and at San Diego, which authors no flow, a four-knot wind
// backing from 200 to 160 turned the runway in use from 27 to 09. Ground sent
// the next departure to 09 while arrivals were still landing on 27, and it
// took off toward an A321 on final three miles out. Below five knots a tailwind
// is no reason to change runways (FAA JO 7110.65 3-5-1), so nothing here
// changes with it.
func calmWindEnd(ends []runwayEnd, preferred map[string]int) runwayEnd {
	longest := 0.0
	for _, end := range ends {
		longest = math.Max(longest, end.lengthM)
	}
	var best runwayEnd
	bestRank, chosen := 0, false
	for _, end := range ends {
		if end.lengthM < longest-sameLengthM {
			continue
		}
		rank := preferred[contract.NormalizeRunway(end.ident)]
		if !chosen || rank > bestRank || (rank == bestRank && end.ident < best.ident) {
			best, bestRank, chosen = end, rank, true
		}
	}
	return best
}

// ApproachPreference ranks a runway end by the instrument approaches published
// to it: a precision approach outranks any number of others, and more
// approaches outrank fewer. It is the end a field is built to land on when the
// wind does not decide.
func ApproachPreference(procedures []contract.Procedure) map[string]int {
	out := map[string]int{}
	for _, procedure := range procedures {
		if procedure.Kind != contract.ProcedureApproach {
			continue
		}
		weight := 1
		if procedure.Approach == contract.ApproachILS || procedure.Approach == contract.ApproachGLS {
			weight = 1000
		}
		for _, runway := range procedure.Runways {
			out[contract.NormalizeRunway(runway)] += weight
		}
	}
	return out
}

// sameLengthM is how close two runways' lengths are to count as one length:
// the published thresholds are surveyed points, and two parallels drawn a few
// metres apart are the same runway to a pilot.
const sameLengthM = 30

type runwayEnd struct {
	ident      string
	headingDeg float64
	// lengthM is the runway's length between its published thresholds, or
	// zero where they are not drawn.
	lengthM float64
}

// endsOf turns each runway into its two landing directions. The heading comes
// from the identifier rather than from the geometry: a runway named 07 is used
// on a heading of about 070 by definition, and the number is what a pilot and a
// controller both say.
func endsOf(runways []contract.Runway) []runwayEnd {
	var ends []runwayEnd
	for _, runway := range runways {
		length := 0.0
		if len(runway.Ends) == 2 && placed(runway.Ends[0]) && placed(runway.Ends[1]) {
			endPosition := runway.Ends[0].Position()
			length = endPosition.SurfaceMeters(runway.Ends[1].Position())
		}
		for _, end := range runway.Ends {
			normalized := contract.NormalizeRunway(end.Ident)
			digits := strings.TrimRight(normalized, "LRC")
			if len(digits) != 2 {
				continue
			}
			number := (int(digits[0]-'0'))*10 + int(digits[1]-'0')
			if number < 1 || number > 36 {
				continue
			}
			ends = append(ends, runwayEnd{ident: end.Ident, headingDeg: float64(number) * 10, lengthM: length})
		}
	}
	return ends
}

// placed reports a threshold the dataset drew, which null island is not.
func placed(end contract.RunwayEnd) bool {
	return end.LatitudeDeg != 0 || end.LongitudeDeg != 0
}

// matchFlow finds the authored configuration whose wind window contains the
// reported wind. A window can wrap through north, which is why this is not a
// simple comparison. A calm or variable wind is in no window, and takes the
// first flow the field publishes whose speed limit admits it: the order is the
// author's, and the first is the field's preferred configuration.
func matchFlow(flows []navdata.Flow, wind contract.Wind, found bool) (navdata.Flow, bool) {
	if !found {
		return navdata.Flow{}, false
	}
	for _, flow := range flows {
		if len(flow.Runways) == 0 {
			continue
		}
		if flow.WindMaxKts > 0 && float64(wind.SpeedKts) > flow.WindMaxKts {
			continue
		}
		if wind.Calm || wind.Variable {
			return flow, true
		}
		if withinBearings(float64(wind.DirectionDeg), flow.WindFromDeg, flow.WindToDeg) {
			return flow, true
		}
	}
	return navdata.Flow{}, false
}

// withinBearings reports whether a bearing lies in a window that may wrap
// through north, so 340 is inside 300 to 020.
func withinBearings(bearing, from, to float64) bool {
	bearing, from, to = norm(bearing), norm(from), norm(to)
	if from <= to {
		return bearing >= from && bearing <= to
	}
	return bearing >= from || bearing <= to
}

func norm(degrees float64) float64 {
	for degrees < 0 {
		degrees += 360
	}
	return math.Mod(degrees, 360)
}

func sameEnd(left, right string) bool {
	return contract.NormalizeRunway(left) == contract.NormalizeRunway(right)
}
