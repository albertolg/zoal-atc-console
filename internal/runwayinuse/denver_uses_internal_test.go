package runwayinuse

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// denver is its runways on their published thresholds and its flows as apt.dat
// writes them.
func denver() *navdata.Airport {
	airport := &navdata.Airport{ICAO: "KDEN", LatitudeDeg: 39.8617, LongitudeDeg: -104.6732}
	end := func(ident string, latitude, longitude float64) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	for _, ends := range [][]contract.RunwayEnd{
		{end("16R", 39.8958007, -104.6960969), end("34L", 39.8518890, -104.6966001)},
		{end("16L", 39.8970398, -104.6868232), end("34R", 39.8641071, -104.6872056)},
		{end("17R", 39.8612475, -104.6601603), end("35L", 39.8283159, -104.6605585)},
		{end("17L", 39.8649507, -104.6413146), end("35R", 39.8320188, -104.6417259)},
		{end("07", 39.8409520, -104.7266683), end("25", 39.8406596, -104.6839511)},
		{end("08", 39.8775588, -104.6622405), end("26", 39.8772463, -104.6195032)},
	} {
		airport.Surface.Runways = append(airport.Surface.Runways, contract.Runway{Ends: ends})
	}
	jets, light := []string{"heavy", "jets"}, []string{"turboprops", "props", "helos", "fighters"}
	use := func(runway string, frequency contract.FrequencyHz, operation string, classes []string) navdata.FlowRule {
		return navdata.FlowRule{Runway: runway, FrequencyHz: frequency, Operations: []string{operation}, Classes: classes}
	}
	flow := func(name string, from, to float64, uses ...navdata.FlowRule) navdata.Flow {
		return navdata.Flow{Name: name, Winds: []navdata.FlowWind{{FromDeg: from, ToDeg: to, MaxKts: 99}}, Runways: uses}
	}
	airport.Flows = []navdata.Flow{
		flow("North", 300, 30, use("34L", 127050000, "arrivals", jets), use("35R", 127050000, "arrivals", light),
			use("34R", 127050000, "departures", light), use("35L", 127050000, "departures", jets)),
		flow("East", 30, 120, use("07", 128250000, "arrivals", nil), use("08", 128250000, "departures", nil)),
		flow("South", 120, 210, use("16R", 128450000, "arrivals", jets), use("17L", 128450000, "arrivals", light),
			use("16L", 128450000, "departures", light), use("17R", 127050000, "departures", jets)),
		flow("West", 210, 300, use("26", 126100000, "arrivals", nil), use("25", 126100000, "departures", nil)),
	}
	return airport
}

// Denver's jets land on two runways in a north or a south wind and depart from two
// beside them, so that no final crosses a departure. Its east and west flows are as
// the field writes them. In kden/3 (28 December 2026) every jet was given 34L or 26.
func TestDenversJetsLandOnTwoRunwaysAndDepartFromTwo(t *testing.T) {
	for name, want := range map[string]struct {
		wind    int
		landing []string
		// departing is by the runway the departure filed.
		departing map[string]string
		frequency map[string]contract.FrequencyHz
	}{
		"north": {340, []string{"35L", "35R"}, map[string]string{"34L": "34L", "34R": "34R", "25": "34R", "": "34R"},
			map[string]contract.FrequencyHz{"34L": 127050000, "34R": 127050000}},
		"south": {170, []string{"16L", "16R"}, map[string]string{"17L": "17L", "17R": "17R", "08": "17R", "": "17R"},
			map[string]contract.FrequencyHz{"17L": 128450000, "17R": 127050000}},
		"east": {80, []string{"07"}, map[string]string{"": "08"}, map[string]contract.FrequencyHz{"08": 128250000}},
		"west": {260, []string{"26"}, map[string]string{"": "25"}, map[string]contract.FrequencyHz{"25": 126100000}},
	} {
		t.Run(name, func(t *testing.T) {
			airport := denver()
			f := fields(t, reporting(0, want.wind, 12), &memoryDecisions{},
				Config{Classes: func(context.Context, string) string { return "jets" }}, airport)
			landed := map[string]int{}
			for i := range 300 {
				inUse, found, err := f.InUse(t.Context(), "KDEN", contract.RunwayQuery{Operation: contract.RunwayArrival,
					FlightID: fmt.Sprintf("flight-%d", i), AircraftType: "B738"})
				require.NoError(t, err)
				require.True(t, found)
				landed[inUse.Runway]++
				assert.ElementsMatch(t, want.landing, inUse.Arrivals)
			}
			assert.Len(t, landed, len(want.landing))
			for _, runway := range want.landing {
				assert.Greater(t, landed[runway], 50, runway)
			}

			concourse := geo.At(39.8584, -104.6737)
			for filed, given := range want.departing {
				inUse, found, err := f.InUse(t.Context(), "KDEN", contract.RunwayQuery{Operation: contract.RunwayDeparture,
					FlightID: "departure", AircraftType: "B738", Position: &concourse, Runway: filed})
				require.NoError(t, err)
				require.True(t, found)
				assert.Equal(t, given, inUse.Runway, "filed %q", filed)
				assert.Equal(t, want.frequency[given], inUse.DepartureFrequencyHz, "filed %q", filed)
			}
		})
	}

	// Tower separates paths that cross only where the runways do, so what the table
	// departs from is parallel to what it lands on in every flow that has both.
	uses := preferences["KDEN"].Uses
	for _, flow := range withUses(denver(), uses).Flows {
		var courses []float64
		for _, rule := range flow.Runways {
			if slices.Contains(uses.Arrivals, rule.Runway) || slices.Contains(uses.Departures, rule.Runway) {
				_, course, found := landing(denver(), rule.Runway)
				require.True(t, found)
				courses = append(courses, course)
			}
		}
		for _, course := range courses {
			assert.InDelta(t, 180, math.Mod(course-courses[0]+540, 360), parallelDeg, flow.Name)
		}
	}
}
