package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Two departures off parallels far enough apart to be two runways. The thresholds, fixes and
// legs are as published (AIRAC 2612).

// published is the procedure each flight is cleared on, by flight.
type published struct {
	board
	field string
}

func (p *published) Strip(_ context.Context, id string) (contract.Strip, bool, error) {
	ident, found := p.board[id]
	return contract.Strip{FlightID: id, Facility: p.field, IFR: true, ClearanceID: "cx-" + id, DepartureProcedure: ident}, found, nil
}

func sidOf(ident, runway string, legs ...contract.ProcedureLeg) contract.Procedure {
	return contract.Procedure{Ident: ident, Kind: contract.ProcedureSID, Runways: []string{runway}, Segments: []contract.ProcedureSegment{{
		Kind: contract.SegmentRunway, Runways: []string{runway}, Legs: legs,
	}}}
}

func parallels(airport, name string, ends ...contract.RunwayEnd) contract.Surface {
	surface := contract.Surface{AirportID: airport, Name: name}
	for i := 0; i < len(ends); i += 2 {
		surface.Runways = append(surface.Runways, contract.Runway{WidthFt: 150, Ends: ends[i : i+2]})
	}
	return surface
}

// worksDenver is 34L and 34R, 2,589 feet apart, the start of 34R 0.73 miles farther north.
func worksDenver(t *testing.T, sids board) *ohareTower {
	o := worksOHare(t, &published{board: sids, field: "KDEN"})
	o.field = parallels("KDEN", "Denver Intl",
		contract.RunwayEnd{Ident: "34L", LatitudeDeg: 39.8518890, LongitudeDeg: -104.6966001},
		contract.RunwayEnd{Ident: "16R", LatitudeDeg: 39.8958007, LongitudeDeg: -104.6960969},
		contract.RunwayEnd{Ident: "34R", LatitudeDeg: 39.8641071, LongitudeDeg: -104.6872056},
		contract.RunwayEnd{Ident: "16L", LatitudeDeg: 39.8970398, LongitudeDeg: -104.6868232},
	)
	o.fixes = map[string]geo.Point{
		"NKATA": geo.At(40.038386, -104.692844), "CAAZZ": geo.At(40.037122, -104.683625),
		"FOAMS": geo.At(39.842789, -104.905611), "KIDNG": geo.At(39.810464, -104.394328),
	}
	climb := contract.ProcedureLeg{Path: "VA", CourseDeg: 353, AltitudeFt: 5934, AltitudeRule: "+"}
	to := func(fix string) contract.ProcedureLeg { return contract.ProcedureLeg{Path: "DF", Fix: fix} }
	o.airport = contract.Airport{ElevationFt: 5434, MagneticVariationDeg: 8, MagneticVariationKnown: true, Procedures: []contract.Procedure{
		sidOf("DDRTH1", "34L", climb, to("NKATA")), sidOf("HHOTH2", "34R", climb, to("CAAZZ")),
		sidOf("CONNR8", "34L", climb, to("FOAMS")), sidOf("EPKEE7", "34R", climb, to("KIDNG")),
	}}
	return o
}

// Both go straight on, half a mile apart: the second goes when the first is three miles ahead.
func TestTwoDeparturesOnOneCourseOffParallelsWaitAsOffOneRunway(t *testing.T) {
	o := worksDenver(t, board{"FIRST": "DDRTH1", "SECOND": "HHOTH2"}).lined("FIRST", "34L").lined("SECOND", "34R")
	require.Contains(t, o.says("FIRST", true), "cleared for takeoff")
	require.Contains(t, o.says("SECOND", true), "line up and wait")
	readsBackLineUp(t, o.flights["SECOND"].h)

	// Off the ground early, and still short of the start of the other runway.
	o.flies("FIRST", 39.8630, -104.69647, 5520, 0.5, 150)
	o.says("FIRST", false)
	assert.Empty(t, o.says("SECOND", false))

	o.flies("FIRST", 39.9100, -104.6959, 7300, 0.5, 185)
	assert.Empty(t, o.says("SECOND", false), "2.8 miles ahead")

	o.flies("FIRST", 39.9170, -104.6958, 7600, 0.5, 190)
	assert.Contains(t, o.says("SECOND", false), "cleared for takeoff")
}

func TestTwoDeparturesOffParallelsGoTogetherOnlyWhereBothAreKnownToTurnApart(t *testing.T) {
	for name, scene := range map[string]struct{ left, right, second string }{
		"west and east":             {"CONNR8", "EPKEE7", "cleared for takeoff"},
		"one straight, one east":    {"DDRTH1", "EPKEE7", "cleared for takeoff"},
		"nothing says where one is": {"CONNR8", "NOWHERE1", "line up and wait"},
	} {
		t.Run(name, func(t *testing.T) {
			o := worksDenver(t, board{"FIRST": scene.left, "SECOND": scene.right}).lined("FIRST", "34L").lined("SECOND", "34R")
			require.Contains(t, o.says("FIRST", true), "cleared for takeoff")
			assert.Contains(t, o.says("SECOND", true), scene.second)
		})
	}
}

// Atlanta's procedures fly the runway's heading to the course published to their first fix.
// 08R meets its at 1.2 miles and 09L at 1.3, so they turn apart in time.
func TestTheTurnOntoAPublishedCourseIsWhereTheHeadingMeetsIt(t *testing.T) {
	o := worksOHare(t, &published{board: board{"NORTH": "CUTTN2", "SOUTH": "BANNG3"}, field: "KATL"})
	o.field = parallels("KATL", "Atlanta",
		contract.RunwayEnd{Ident: "08R", LatitudeDeg: 33.646786, LongitudeDeg: -84.438361},
		contract.RunwayEnd{Ident: "26L", LatitudeDeg: 33.646794, LongitudeDeg: -84.405508},
		contract.RunwayEnd{Ident: "09L", LatitudeDeg: 33.634706, LongitudeDeg: -84.448022},
		contract.RunwayEnd{Ident: "27R", LatitudeDeg: 33.634703, LongitudeDeg: -84.408908},
	)
	o.fixes = map[string]geo.Point{"HRSHL": geo.At(33.682769, -84.279567), "GRITZ": geo.At(33.602144, -84.276336)}
	heading := contract.ProcedureLeg{Path: "VI", CourseDeg: 95}
	o.airport = contract.Airport{ElevationFt: 1026, MagneticVariationDeg: -5, MagneticVariationKnown: true, Procedures: []contract.Procedure{
		sidOf("CUTTN2", "08R", heading, contract.ProcedureLeg{Path: "CF", Fix: "HRSHL", CourseDeg: 72}),
		sidOf("BANNG3", "09L", heading, contract.ProcedureLeg{Path: "CF", Fix: "GRITZ", CourseDeg: 115}),
	}}
	o.lined("NORTH", "08R").lined("SOUTH", "09L")
	require.Contains(t, o.says("NORTH", true), "cleared for takeoff")
	assert.Contains(t, o.says("SOUTH", true), "cleared for takeoff")
}

// The next one off 34L has its three miles first, because 34R begins farther along. The one
// on 34R was waiting before it, and goes before it.
func TestAStreamOffOneParallelDoesNotKeepADepartureOnTheOther(t *testing.T) {
	o := worksDenver(t, board{"FIRST": "DDRTH1", "SECOND": "HHOTH2", "THIRD": "DDRTH1"}).lined("FIRST", "34L").lined("SECOND", "34R")
	require.Contains(t, o.says("FIRST", true), "cleared for takeoff")
	require.Contains(t, o.says("SECOND", true), "line up and wait")
	readsBackLineUp(t, o.flights["SECOND"].h)

	o.flies("FIRST", 39.8900, -104.6962, 6200, 0.5, 170)
	o.says("FIRST", false)
	o.lined("THIRD", "34L")
	for range 4 {
		o.advance(10 * time.Second)
		require.Empty(t, o.says("SECOND", false))
	}
	o.flies("FIRST", 39.9080, -104.6959, 7200, 0.5, 185)
	require.Empty(t, o.says("SECOND", false))
	assert.Contains(t, o.says("THIRD", true), "line up and wait")

	o.flies("FIRST", 39.9170, -104.6958, 7600, 0.5, 190)
	assert.Contains(t, o.says("SECOND", false), "cleared for takeoff")
}
