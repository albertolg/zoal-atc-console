package tower_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// fixOff is a fix twenty miles from the 25 threshold, this many degrees right
// of the runway heading (negative for left).
func fixOff(degrees float64) contract.Fixes {
	from := places["threshold25"]
	course := (bearing("threshold25", "threshold07") + degrees) * math.Pi / 180
	fix := contract.Fix{
		Ident:        "SELES",
		LatitudeDeg:  from[0] + 20*math.Cos(course)/60,
		LongitudeDeg: from[1] + 20*math.Sin(course)/(60*math.Cos(from[0]*math.Pi/180)),
	}
	return contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		return fix, strings.EqualFold(ident, fix.Ident), nil
	})
}

// variationDeg is Ottawa's, east-positive: about thirteen degrees west.
const variationDeg = -13.0

// ottawaPublishing is CYOW as published, with these departure procedures.
func ottawaPublishing(procedures ...contract.Procedure) contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		return contract.Airport{
			ICAO: "CYOW", MagneticVariationDeg: variationDeg, MagneticVariationKnown: true,
			Procedures: procedures,
		}, strings.EqualFold(icao, "CYOW"), nil
	})
}

// engines is the FAA's published engine class for the types these fly.
func engines() contract.AircraftSizes {
	published := map[string]string{"A321": "jet", "A339": "jet", "E195": "jet", "DH8D": "turboprop"}
	return contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		engine, found := published[strings.ToUpper(designator)]
		return contract.AircraftSize{WingspanFt: 100, Engine: engine}, found
	})
}

// departingWith is Ottawa Tower with this aircraft's clearance on the board.
func departingWith(t *testing.T, procedure string, fixes contract.Fixes, procedures ...contract.Procedure) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Airports: ottawaPublishing(procedures...), Sizes: engines(),
		Model:    judging("departure_request", 0.95, map[string]string{"runway": "25"}),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
		Strips: &oneStrip{strip: contract.Strip{
			Facility: "CYOW", Callsign: "TEST123", IFR: true, ClearanceID: "cx-1",
			DepartureProcedure: procedure, Route: "DCT SELES DCT KANUR",
		}},
		Fixes: fixes,
	})
}

// headingOff is the runway heading turned by this many degrees, as a magnetic
// heading a controller assigns, said.
func headingOff(degrees float64) string {
	return said(int(math.Round(math.Mod(bearing("threshold25", "threshold07")+degrees-variationDeg+360, 360)/5)) * 5)
}

func said(heading int) string {
	words := map[rune]string{'0': "zero", '1': "one", '2': "two", '3': "three", '4': "four",
		'5': "five", '6': "six", '7': "seven", '8': "eight", '9': "niner"}
	var said []string
	for _, digit := range fmt.Sprintf("%03d", heading) {
		said = append(said, words[digit])
	}
	return strings.Join(said, " ")
}

// Out of CYUL AC21 left 24L 1.2 minutes behind PD2466, a DH8D, three miles
// behind it on a common course, and was a mile behind it at the same altitude
// by Departure's first look: both flew the runway heading, and the faster one
// closed. A departure with no procedure to fly is turned off the leader's
// course with its takeoff clearance, toward its first fix (FAA JO 7110.65
// 5-8-2, 5-8-3).
func TestADepartureBehindAnotherOnTheSameCourseIsTurnedAway(t *testing.T) {
	h := departingWith(t, "", fixOff(60))
	h.World(departedAhead(holdingAs("A321"), 3.5, "DH8D"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, turn right heading "+
		headingOff(20)+", cleared for takeoff.", result.Transmission.Text)
	assert.True(t, towerState(t, h).Clearance.Initial.Right)
}

// The route decides the side. A first fix to the left is a left turn.
func TestTheTurnIsTowardTheRoute(t *testing.T) {
	h := departingWith(t, "", fixOff(-70))
	h.World(departedAhead(holdingAs("A321"), 3.5, "DH8D"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "turn left heading "+headingOff(-20)+", cleared for takeoff")
}

// Diverging, the minimum is one mile rather than three: two miles behind a
// medium on the same course, a heavy turned away goes now rather than waiting
// on the runway.
func TestADivergingHeadingIsOneMileBehind(t *testing.T) {
	h := departingWith(t, "", fixOff(60))
	h.World(departedAhead(holdingAs("A339"), 2, "E195"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "turn right heading")
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

// A published departure is the course the pilot was cleared to fly, and Tower
// does not amend it: that aircraft waits for three miles instead.
func TestAProcedureIsNotTurnedOffAndWaitsForTheInterval(t *testing.T) {
	h := departingWith(t, "OTTAW5", fixOff(60))
	h.World(departedAhead(holdingAs("A339"), 2, "E195"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
}

// Nobody ahead, or the one ahead already turned off: the runway heading.
func TestNoHeadingWithoutADepartureAheadOnTheSameCourse(t *testing.T) {
	for name, world := range map[string]contract.WorldView{
		"nobody ahead": holdingAs("A321"),
		"leader turned": func() contract.WorldView {
			view := departedAhead(holdingAs("A321"), 3.5, "DH8D")
			view.Tracks[0].GroundTrackDeg = math.Mod(view.Tracks[0].GroundTrackDeg+30, 360)
			return view
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			h := departingWith(t, "", fixOff(60))
			h.World(world)
			result, err := h.Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared for takeoff.",
				result.Transmission.Text)
		})
	}
}

// runwayMagnetic is runway 25's heading as Ottawa's procedures publish it.
func runwayMagnetic() int {
	return int(math.Round(math.Mod(bearing("threshold25", "threshold07")-variationDeg+360, 360)))
}

// sid is a departure procedure off 25 that flies the runway heading to a
// thousand feet and then turns onto turnedTo, magnetic, on vectors.
func sid(ident string, turnedTo int) contract.Procedure {
	return contract.Procedure{
		Kind: contract.ProcedureSID, Ident: ident, Runways: []string{"25"},
		Segments: []contract.ProcedureSegment{{
			Kind: contract.SegmentRunway, Transition: "RW25", Runways: []string{"25"},
			Legs: []contract.ProcedureLeg{
				{Path: "VA", CourseDeg: runwayMagnetic(), AltitudeFt: 1000, AltitudeRule: "+"},
				{Path: "VM", CourseDeg: turnedTo},
			},
		}},
	}
}

// The heading is the field's own where the field publishes one. A tower's
// initial headings come from its letter of agreement, which no file carries;
// the procedures published for the runway are written from the same agreement,
// and their opening headings are the fan. The one nearest the route that
// diverges from the leader is said exactly as published.
func TestTheHeadingComesFromTheRunwaysPublishedFan(t *testing.T) {
	right, left := runwayMagnetic()+35, runwayMagnetic()-40
	h := departingWith(t, "", fixOff(60), sid("RIGHT1", right), sid("LEFT1", left))
	h.World(departedAhead(holdingAs("A321"), 3.5, "DH8D"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "turn right heading "+said(right)+", cleared for takeoff")
}

// A field whose variation is not known gets no heading: a true course said as
// a heading is ten or more degrees wrong at this latitude. The interval decides.
func TestNoHeadingWithoutTheFieldsVariation(t *testing.T) {
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, map[string]string{"runway": "25"}),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(), Fixes: fixOff(60),
		Strips: &oneStrip{strip: contract.Strip{Facility: "CYOW", Callsign: "TEST123", IFR: true,
			ClearanceID: "cx-1", Route: "DCT SELES"}},
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW"}, true, nil
		}),
	})
	h.World(departedAhead(holdingAs("A339"), 2, "E195"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
}

// A jet behind a slower aircraft on the same procedure closes on it, so three
// miles at takeoff is not three miles when Departure has it (5-8-3: consider
// known aircraft performance). A jet climbing at 250 knots behind a turboprop
// at 180 closes about two and a third miles in two minutes, and waits for that
// much more; a turboprop behind it does not.
func TestAJetWaitsLongerBehindASlowerAircraftOnTheSameCourse(t *testing.T) {
	for name, test := range map[string]struct {
		follower string
		miles    float64
		waits    bool
	}{
		"jet 3.5 behind a turboprop": {"A321", 3.5, true},
		"jet 6 behind a turboprop":   {"A321", 6, false},
		"turboprop 3.5 behind one":   {"DH8D", 3.5, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := departingWith(t, "OTTAW5", fixOff(60))
			h.World(departedAhead(holdingAs(test.follower), test.miles, "DH8D"))
			result, err := h.Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			if test.waits {
				assert.Contains(t, result.Transmission.Text, "line up and wait")
			} else {
				assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
			}
		})
	}
}

// Out of Haneda a jet ahead on the departure path, level at 160 knots, held a
// jet behind it at six miles for minutes: three for the radar minimum and three
// more for overtaking an aircraft that was about to accelerate to the same 250
// knots (T31). A jet leader is taken at a jet's climb speed, so four miles
// behind an A321 is enough on a common course.
func TestASlowJetAheadIsNotOvertaken(t *testing.T) {
	h := departingWith(t, "", nil)
	h.World(departedAhead(holdingAs("A321"), 4, "A321"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

// A turboprop ahead at the same distance is still overtaken.
func TestASlowTurbopropAheadIsStillOvertaken(t *testing.T) {
	h := departingWith(t, "", nil)
	h.World(departedAhead(holdingAs("A321"), 4, "DH8D"))

	result, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared for takeoff")
}
