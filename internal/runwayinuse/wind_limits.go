package runwayinuse

import (
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A flow in the simulator's data is used between two wind directions, whatever the
// wind's strength. Denver's north flow ends at 300 degrees, so 290 at 14 knots turned
// the field to its west flow, which lands on one runway and departs from another
// (kden/4). The real tower stayed north that hour: it goes west only for a strong
// crosswind.
//
// So the table may give a flow the crosswind it is used up to. That only ever adds winds
// to a flow. Where no flow is within its limits, the field's own rules decide as they do
// without an entry.

// WindLimits are the crosswinds a field uses its flows in, gusts included.
type WindLimits struct {
	// Flows are the flows these limits are for, by name.
	Flows []string `yaml:"flows"`
	// CrosswindKts is the limit on dry runways, and WetCrosswindKts on wet ones.
	CrosswindKts    float64 `yaml:"crosswind_kts"`
	WetCrosswindKts float64 `yaml:"wet_crosswind_kts"`
}

const (
	// takeUpKts is how far inside its limits the wind is for the field to turn to a flow
	// it is not using. It keeps the one it uses up to the limits themselves, so a wind on
	// a limit does not turn it back and forth. Three knots is what is still called calm.
	takeUpKts = 3.0
	// programVisibilityM is the least visibility the limits are used in: a mile (FAA
	// Order 8400.9 7 b).
	programVisibilityM = 1609
)

// withWindLimits is a field's flows with the ones first that are within the table's
// limits in this wind, for any wind direction. inUse is the flow the field is using.
func withWindLimits(airport *navdata.Airport, limits WindLimits, observation contract.Observation, inUse string) []navdata.Flow {
	if len(limits.Flows) == 0 || !observation.Wind.Known() {
		return airport.Flows
	}
	crosswindKts, applies := limits.crosswindIn(observation)
	if !applies {
		return airport.Flows
	}
	var within []navdata.Flow
	for _, flow := range airport.Flows {
		if !slices.ContainsFunc(limits.Flows, func(name string) bool { return sameFlow(name, flow.Name) }) {
			continue
		}
		insideKts := takeUpKts
		if flow.Name == inUse {
			insideKts = 0
		}
		if !withinLimits(airport, flow, observation.Wind, crosswindKts, insideKts) {
			continue
		}
		flow.Winds = nil
		within = append(within, flow)
	}
	return append(within, airport.Flows...)
}

func sameFlow(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

// crosswindIn is the limit for the surface the weather leaves. False in weather the
// order does not let a field choose its runways in: a thunderstorm or squall, a
// visibility under a mile, or anything frozen, which may lie on the runway.
func (l *WindLimits) crosswindIn(observation contract.Observation) (float64, bool) {
	if !observation.CAVOK && observation.VisibilityMeters > 0 && observation.VisibilityMeters < programVisibilityM {
		return 0, false
	}
	limit := l.CrosswindKts
	for _, phenomenon := range observation.Phenomena {
		group := strings.ToUpper(phenomenon)
		if strings.Contains(group, "TS") || strings.Contains(group, "SQ") || strings.Contains(group, "FC") {
			return 0, false
		}
		if strings.HasPrefix(group, "VC") {
			continue
		}
		for _, frozen := range []string{"SN", "SG", "PL", "GR", "GS", "IC", "FZ", "UP"} {
			if strings.Contains(group, frozen) {
				return 0, false
			}
		}
		if strings.Contains(group, "RA") || strings.Contains(group, "DZ") {
			limit = l.WetCrosswindKts
		}
	}
	return limit, true
}

// withinLimits reports whether every runway of a flow has a headwind, and no more
// crosswind than the limit, with this many knots to spare. The wind is by true north and
// so is the course. The simulator's own windows leave no tailwind either.
func withinLimits(airport *navdata.Airport, flow navdata.Flow, wind contract.Wind, crosswindKts, insideKts float64) bool {
	gusting := wind
	gusting.SpeedKts = max(wind.SpeedKts, wind.GustKts)
	for _, use := range flow.Runways {
		_, courseDeg, found := landing(airport, contract.NormalizeRunway(use.Runway))
		if !found || wind.HeadwindOn(courseDeg) < insideKts || gusting.CrosswindOn(courseDeg) > crosswindKts-insideKts {
			return false
		}
	}
	return len(flow.Runways) > 0
}
