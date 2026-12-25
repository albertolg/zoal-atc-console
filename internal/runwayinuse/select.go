package runwayinuse

import (
	"math"
	"strings"
	"time"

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
// facility actually does, including preferences that have nothing to do with
// the wind. Only when no flow matches does this fall back to arithmetic on the
// wind.
//
// A calm or variable wind has no direction to choose from, so it takes the
// field's preferred configuration: the first flow it publishes that admits the
// wind's speed. A flow's ceiling, visibility and hours are held to as well as
// its winds, the hours at the time of the observation. Where no flow applies, the same wind takes a stable choice
// rather than none, because departure procedures depend on a runway.
//
// It returns nothing when there is no observation: the pilot would read back
// and act on a runway chosen from no information.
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

	if flow, matched := matchFlow(flows, observation, found); matched {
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
		// Below five knots the facility's calm wind runway is used (FAA JO
		// 7110.65 3-5-1), and a field that authors no flow has not named one.
		// The longest runway stands in for it: every aircraft that can land at
		// the field can land on it, and it is usually the one with instrument
		// approaches.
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
// choose. The wind has no say, because below five knots a tailwind is no reason
// to change runways (FAA JO 7110.65 3-5-1), and following a light, shifting
// wind would turn the field against its own traffic.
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

// sameLengthM is how close two runways' lengths are to count as one length: the
// published thresholds are surveyed points, so two equal parallels can differ
// by a few metres.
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

// matchFlow finds the first authored configuration whose every rule the
// observation meets. A flow with no wind rule is used in any wind, as is one
// whose rules admit the speed of a calm or variable wind, which is in no window:
// the order is the author's, and the first is the field's preferred
// configuration.
func matchFlow(flows []navdata.Flow, observation contract.Observation, found bool) (navdata.Flow, bool) {
	if !found {
		return navdata.Flow{}, false
	}
	for _, flow := range flows {
		if len(flow.Runways) > 0 && inWinds(flow, observation.Wind) && inHours(flow, observation.ObservedAt) &&
			aboveCeiling(flow, observation) && inVisibility(flow, observation) {
			return flow, true
		}
	}
	return navdata.Flow{}, false
}

// inWinds reports whether any of a flow's wind rules admits the wind.
func inWinds(flow navdata.Flow, wind contract.Wind) bool {
	if len(flow.Winds) == 0 {
		return true
	}
	for _, rule := range flow.Winds {
		if admits(rule, wind) {
			return true
		}
	}
	return false
}

// inHours reports whether a flow is used at this time of day.
func inHours(flow navdata.Flow, at time.Time) bool {
	if len(flow.Hours) == 0 {
		return true
	}
	at = at.UTC()
	minute := at.Hour()*60 + at.Minute()
	for _, hours := range flow.Hours {
		if hours.FromMin <= hours.ToMin && minute >= hours.FromMin && minute <= hours.ToMin {
			return true
		}
		if hours.FromMin > hours.ToMin && (minute >= hours.FromMin || minute <= hours.ToMin) {
			return true
		}
	}
	return false
}

// aboveCeiling reports whether the reported ceiling is at least the flow's. A
// sky with no broken or overcast layer has no ceiling, and meets any. The layers
// are read here because CeilingFtAGL answers zero for a layer on the ground too.
func aboveCeiling(flow navdata.Flow, observation contract.Observation) bool {
	for _, layer := range observation.Clouds {
		if layer.Ceiling() && float64(layer.BaseFtAGL) < flow.CeilingFt {
			return false
		}
	}
	return observation.VerticalVisibilityFt == 0 || float64(observation.VerticalVisibilityFt) >= flow.CeilingFt
}

// inVisibility reports whether the reported visibility is at least the flow's.
// A report of ten kilometres or more meets any, being the most many stations
// can say, and one that gives no visibility rules nothing out.
func inVisibility(flow navdata.Flow, observation contract.Observation) bool {
	meters := observation.VisibilityMeters
	if observation.CAVOK || meters == 0 || meters >= unlimitedMeters {
		return true
	}
	// A metre of slack, because three miles is reported as a whole number of
	// metres.
	return float64(meters)+1 >= flow.VisibilitySM*metersPerStatuteMile
}

const (
	unlimitedMeters      = 10000
	metersPerStatuteMile = 1609.344
)

// admits reports whether a wind is one a flow's rule names.
func admits(rule navdata.FlowWind, wind contract.Wind) bool {
	if rule.MaxKts > 0 && float64(wind.SpeedKts) > rule.MaxKts {
		return false
	}
	return wind.Calm || wind.Variable || rule.ToDeg-rule.FromDeg >= 359 ||
		withinBearings(float64(wind.DirectionDeg), rule.FromDeg, rule.ToDeg)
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
