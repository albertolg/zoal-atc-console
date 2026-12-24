package navdata

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ottawaSource is a hand-made Ottawa: 07/25, a hold short of 25, one SID and
// one fix, 13 degrees west.
type ottawaSource struct{}

var (
	end07 = contract.RunwayEnd{Ident: "07", LatitudeDeg: 45.3157, LongitudeDeg: -75.6737}
	end25 = contract.RunwayEnd{Ident: "25", LatitudeDeg: 45.3232, LongitudeDeg: -75.6484}
	hold  = contract.SurfaceNode{ID: "H25", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: 45.3245, LongitudeDeg: -75.6480}
)

func (*ottawaSource) Airport(_ context.Context, icao string) (*Airport, bool, error) {
	if icao != "CYOW" {
		return nil, false, nil
	}
	return &Airport{
		ICAO: "CYOW", ElevationFt: 374, LatitudeDeg: 45.32, LongitudeDeg: -75.67,
		Surface: contract.Surface{AirportID: "CYOW",
			Runways: []contract.Runway{{Ends: []contract.RunwayEnd{end07, end25}}},
			Nodes:   []contract.SurfaceNode{hold, {ID: "G12", Kind: contract.SurfaceParking, LatitudeDeg: 45.327, LongitudeDeg: -75.66}}},
		Procedures: []contract.Procedure{{Kind: contract.ProcedureSID, Ident: "OTWA1", Runways: []string{"25"},
			Segments: []contract.ProcedureSegment{{Kind: contract.SegmentRunway, Transition: "RW25", Runways: []string{"25"}, Legs: []contract.ProcedureLeg{
				{Path: "VA", CourseDeg: 260, AltitudeFt: 1000},
				{Path: "DF", Fix: "TUKIR"},
			}}}},
			// Ends as COMIX2 into San Diego does: a VM leg whose fix field is
			// the airport, which is in no fix or navaid file.
			{Kind: contract.ProcedureSTAR, Ident: "TUKIR2",
				Segments: []contract.ProcedureSegment{{Kind: contract.SegmentCommon, Transition: "ALL", Legs: []contract.ProcedureLeg{
					{Path: "IF", Fix: "TUKIR", AltitudeFt: 9000, AltitudeRule: "B"},
					{Path: "VM", Fix: "CYOW", CourseDeg: 70},
				}}}}},
	}, true, nil
}

func (*ottawaSource) Fix(_ context.Context, ident string, _, _ float64) (Fix, bool, error) {
	if ident == "TUKIR" {
		return Fix{Ident: "TUKIR", LatitudeDeg: 45.10, LongitudeDeg: -76.10}, true, nil
	}
	return Fix{}, false, nil
}

func (*ottawaSource) Variation(context.Context, float64, float64) (float64, bool, error) {
	return -13, true, nil
}

func TestPlacesResolveARunwayEnd(t *testing.T) {
	places := NewPlaces(&ottawaSource{})
	runway, ok := places.Runway("CYOW", "25")
	require.True(t, ok)
	assert.Equal(t, "25", runway.Ident)
	assert.InDelta(t, 45.3232, runway.Threshold.LatitudeDeg, 1e-9)
	assert.InDelta(t, motion.BearingDeg(motion.At(45.3232, -75.6484), motion.At(45.3157, -75.6737)), runway.CourseDeg, 1e-9)
	assert.Equal(t, 374.0, runway.ElevationFt)
	_, ok = places.Runway("CYOW", "14")
	assert.False(t, ok)
	_, ok = places.Runway("KJFK", "25")
	assert.False(t, ok)
}

func TestPlacesResolveAProcedure(t *testing.T) {
	places := NewPlaces(&ottawaSource{})
	legs, ok := places.Procedure("CYOW", "otwa1", "25")
	require.True(t, ok)
	require.Len(t, legs, 2)
	assert.Equal(t, motion.Leg{Path: "VA", CourseDeg: 247, AltitudeFt: 1000}, legs[0], "260 magnetic is 247 true")
	assert.Equal(t, motion.Leg{Path: "DF", Fix: motion.At(45.10, -76.10), HasFix: true}, legs[1])
	_, ok = places.Procedure("CYOW", "NOPE1", "25")
	assert.False(t, ok)
}

// A procedure leg naming the airport as its fix is the airport. Into San
// Diego COMIX2's last leg, a VM with KSAN in the fix field, failed the whole
// arrival, so DAL2572, told to descend via it, flew its filed route instead:
// back to its start at Seattle.
func TestPlacesResolveAProcedureEndingAtTheAirport(t *testing.T) {
	places := NewPlaces(&ottawaSource{})
	legs, ok := places.Procedure("CYOW", "TUKIR2", "")
	require.True(t, ok)
	require.Len(t, legs, 2)
	assert.Equal(t, motion.At(45.10, -76.10), legs[0].Fix)
	assert.True(t, legs[1].HasFix)
	assert.Equal(t, motion.At(45.32, -75.67), legs[1].Fix, "the airport's own position")
	assert.Equal(t, "VM", legs[1].Path)
}

// withApproach is Ottawa with an approach to 25 that TUKIR begins, its last leg
// the runway, which no file of fixes has.
type withApproach struct{ ottawaSource }

func (*withApproach) Airport(ctx context.Context, icao string) (*Airport, bool, error) {
	airport, found, err := (&ottawaSource{}).Airport(ctx, icao)
	if airport != nil {
		airport.Procedures = []contract.Procedure{{Kind: contract.ProcedureApproach, Ident: "R25-Z", Runways: []string{"25"}, Transitions: []string{"TUKIR"},
			Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentEnroute, Transition: "TUKIR", Legs: []contract.ProcedureLeg{{Path: "IF", Fix: "TUKIR", AltitudeFt: 3000, AltitudeRule: "+"}}},
				{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{{Path: "CF", Fix: "RW25", CourseDeg: 255}}},
			}}}
	}
	return airport, found, err
}

// An approach's runway is its own threshold (#1444, #1445).
func TestPlacesResolveAnApproachFromItsFixToTheRunway(t *testing.T) {
	places := NewPlaces(&withApproach{})
	legs, ok := places.ApproachFrom("CYOW", "R25-Z", "25", "TUKIR")
	require.True(t, ok)
	require.Len(t, legs, 2)
	assert.Equal(t, motion.At(45.10, -76.10), legs[0].Fix)
	assert.Equal(t, 3000.0, legs[0].AltitudeFt)
	assert.Equal(t, motion.At(end25.LatitudeDeg, end25.LongitudeDeg), legs[1].Fix)
	_, ok = places.ApproachFrom("CYOW", "R25-Z", "25", "NOPE")
	assert.False(t, ok)
	_, ok = places.Procedure("CYOW", "R25-Z", "25")
	assert.True(t, ok)
}

func TestPlacesFindTheHoldShortOnARoute(t *testing.T) {
	places := NewPlaces(&ottawaSource{})
	atHold := motion.At(45.3246, -75.6481)
	route := []motion.Point{motion.At(45.327, -75.66), atHold, motion.At(45.3232, -75.6484)}
	assert.Equal(t, []motion.Point{atHold}, places.HoldShort("CYOW", route, []string{"25"}))
	assert.Empty(t, places.HoldShort("CYOW", route, []string{"14"}))
	assert.Nil(t, places.HoldShort("KJFK", route, []string{"25"}))
}

func TestPlacesFixesAndVariation(t *testing.T) {
	places := NewPlaces(&ottawaSource{})
	fix, ok := places.Fix("TUKIR", motion.At(45, -75))
	require.True(t, ok)
	assert.Equal(t, motion.At(45.10, -76.10), fix)
	_, ok = places.Fix("ZZZZZ", motion.At(45, -75))
	assert.False(t, ok)
	assert.Equal(t, -13.0, places.Variation(motion.At(45, -75)))
}

// A runway has a hold line at every taxiway that meets it, named by either
// end: the one on the route is the one that counts. Out of Ottawa an AI
// aircraft drove across 32 because only the first hold node was looked at.
func TestPlacesFindTheHoldShortOnTheRouteAmongMany(t *testing.T) {
	far := contract.SurfaceNode{ID: "H07", Kind: contract.SurfaceRunwayHold, Runway: "07", LatitudeDeg: 45.3150, LongitudeDeg: -75.6760}
	source := &manyHolds{far: far}
	places := NewPlaces(source)
	atFar := motion.At(45.31505, -75.67605)
	route := []motion.Point{motion.At(45.327, -75.66), atFar}
	assert.Equal(t, []motion.Point{atFar}, places.HoldShort("CYOW", route, []string{"25"}),
		"held short of 25 at the line named 07: the same pavement")
}

type manyHolds struct{ far contract.SurfaceNode }

func (m *manyHolds) Airport(ctx context.Context, icao string) (*Airport, bool, error) {
	airport, found, err := (&ottawaSource{}).Airport(ctx, icao)
	if err != nil || !found {
		return nil, found, err
	}
	airport.Surface.Nodes = append([]contract.SurfaceNode{hold}, append(airport.Surface.Nodes, m.far)...)
	return airport, true, nil
}
func (*manyHolds) Fix(ctx context.Context, ident string, lat, lon float64) (Fix, bool, error) {
	return (&ottawaSource{}).Fix(ctx, ident, lat, lon)
}
func (*manyHolds) Variation(ctx context.Context, lat, lon float64) (float64, bool, error) {
	return (&ottawaSource{}).Variation(ctx, lat, lon)
}

// The hold line on the route, not one the route only passes. At Los Angeles
// ABX1920 was cleared along Bravo to 25R at B1 and stopped at Bravo's junction
// with Foxtrot, 25 metres from Foxtrot's hold line, for good. The places are
// the field's own.
func TestPlacesHoldShortPassesAHoldLineOffTheRoute(t *testing.T) {
	places := NewPlaces(&exits{nodes: []contract.SurfaceNode{
		{ID: "n55", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: 33.940271, LongitudeDeg: -118.383368},
		{ID: "n58", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: 33.940643, LongitudeDeg: -118.380078},
	}})
	atB1 := motion.At(33.940643, -118.380078)
	route := []motion.Point{
		motion.At(33.941216, -118.383512), // Charlie at C1
		motion.At(33.94049, -118.383401),  // Bravo at Foxtrot
		motion.At(33.940827, -118.380106), // Bravo at B1, 21 metres from its line
		atB1,
	}
	assert.Equal(t, []motion.Point{atB1}, places.HoldShort("CYOW", route, []string{"25"}))
}

// A route across a runway has a hold line on each side of it, and the aircraft
// stops at the first.
func TestPlacesHoldShortStopsBeforeTheRunwayItCrosses(t *testing.T) {
	near, far := motion.At(33.940271, -118.383368), motion.At(33.938771, -118.383148)
	places := NewPlaces(&exits{nodes: []contract.SurfaceNode{
		{ID: "n54", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: far.LatitudeDeg, LongitudeDeg: far.LongitudeDeg},
		{ID: "n55", Kind: contract.SurfaceRunwayHold, Runway: "07", LatitudeDeg: near.LatitudeDeg, LongitudeDeg: near.LongitudeDeg},
	}})
	route := []motion.Point{motion.At(33.94049, -118.383401), near, far}
	assert.Equal(t, []motion.Point{near}, places.HoldShort("CYOW", route, []string{"25"}))
}

// Off the runway after landing: the hold line ahead, nearest, and on past it
// onto the taxiway.
func TestPlacesFindTheExitAhead(t *testing.T) {
	behind := contract.SurfaceNode{ID: "HB", Kind: contract.SurfaceRunwayHold, Runway: "07", LatitudeDeg: 45.3232 + 0.0008, LongitudeDeg: -75.6484 + 0.0004}
	ahead := contract.SurfaceNode{ID: "HA", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: 45.3195 + 0.0008, LongitudeDeg: -75.6610 + 0.0004}
	far := contract.SurfaceNode{ID: "HF", Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: 45.3160 + 0.0008, LongitudeDeg: -75.6720 + 0.0004}
	places := NewPlaces(&exits{nodes: []contract.SurfaceNode{behind, far, ahead}})
	rolling := motion.At(45.3215, -75.6540) // between 25's threshold and the hold ahead, heading down 25
	course := motion.BearingDeg(motion.At(end25.LatitudeDeg, end25.LongitudeDeg), motion.At(end07.LatitudeDeg, end07.LongitudeDeg))
	route := places.Exit("CYOW", "25", rolling, course)
	require.Len(t, route, 3)
	holdAt := motion.At(ahead.LatitudeDeg, ahead.LongitudeDeg)
	assert.Equal(t, holdAt, route[1], "the nearest hold ahead, not the one behind")
	a, b := motion.At(end25.LatitudeDeg, end25.LongitudeDeg), motion.At(end07.LatitudeDeg, end07.LongitudeDeg)
	assert.Less(t, abs(motion.CrossTrackNM(a, b, route[0]))*motion.MetresPerNM, 1.0, "abeam it, on the centreline")
	assert.InDelta(t, 100, motion.DistanceNM(route[1], route[2])*motion.MetresPerNM, 1)
	assert.Greater(t, abs(motion.CrossTrackNM(a, b, route[2])), abs(motion.CrossTrackNM(a, b, route[1])), "beyond is further off the runway")
	assert.Nil(t, places.Exit("CYOW", "14", rolling, course))
	assert.Nil(t, places.Exit("KJFK", "25", rolling, course))
}

type exits struct{ nodes []contract.SurfaceNode }

func (e *exits) Airport(ctx context.Context, icao string) (*Airport, bool, error) {
	airport, found, err := (&ottawaSource{}).Airport(ctx, icao)
	if err != nil || !found {
		return nil, found, err
	}
	airport.Surface.Nodes = e.nodes
	return airport, true, nil
}
func (*exits) Fix(ctx context.Context, ident string, lat, lon float64) (Fix, bool, error) {
	return (&ottawaSource{}).Fix(ctx, ident, lat, lon)
}
func (*exits) Variation(ctx context.Context, lat, lon float64) (float64, bool, error) {
	return (&ottawaSource{}).Variation(ctx, lat, lon)
}

// The live finding: ACA112 slowed on Toronto's 05 just past a turn-off and
// turned back up the runway to it. The nearest hold is not the exit when it is
// behind the aircraft; the next one ahead is.
func TestTheExitIsNeverBehindTheAircraft(t *testing.T) {
	a, b := motion.At(end25.LatitudeDeg, end25.LongitudeDeg), motion.At(end07.LatitudeDeg, end07.LongitudeDeg)
	course := motion.BearingDeg(a, b)
	rolling := motion.Destination(a, course, 0.6)
	side := func(alongNM float64) contract.SurfaceNode {
		p := motion.Destination(motion.Destination(a, course, alongNM), course+90, 0.05)
		return contract.SurfaceNode{ID: fmt.Sprint(alongNM), Kind: contract.SurfaceRunwayHold, Runway: "25", LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg}
	}
	justBehind, ahead := side(0.58), side(0.9)
	places := NewPlaces(&exits{nodes: []contract.SurfaceNode{justBehind, ahead}})
	route := places.Exit("CYOW", "25", rolling, course)
	require.Len(t, route, 3)
	assert.Equal(t, motion.At(ahead.LatitudeDeg, ahead.LongitudeDeg), route[1], "the hold ahead, not the nearer one behind")
	for _, p := range route {
		assert.GreaterOrEqual(t, motion.AlongTrackNM(rolling, motion.Destination(rolling, course, 1), p)*motion.MetresPerNM, 30.0, "nothing on the route is behind the aircraft")
	}

	// With nothing ahead it turns off where it is, never back to abeam.
	places = NewPlaces(&exits{nodes: []contract.SurfaceNode{justBehind}})
	route = places.Exit("CYOW", "25", rolling, course)
	require.Len(t, route, 2)
	assert.Equal(t, motion.At(justBehind.LatitudeDeg, justBehind.LongitudeDeg), route[0])
}
