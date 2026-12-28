package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// watsn4 is O'Hare's WATSN4: from the southeast, north along the lake to CENAK, and
// then west on heading 270 until told otherwise. The file names the field as the fix
// of that heading.
var watsn4 = contract.Procedure{
	Kind: contract.ProcedureSTAR, Ident: "WATSN4", AllRunways: true, Transitions: []string{"FWA"},
	Segments: []contract.ProcedureSegment{
		{Kind: contract.SegmentEnroute, Transition: "FWA", Legs: []contract.ProcedureLeg{
			{Fix: "DAIFE", Path: "IF"}, {Fix: "WATSN", Path: "TF"}}},
		{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
			{Fix: "WATSN", Path: "IF"}, {Fix: "HAUPO", Path: "TF"}, {Fix: "HULLS", Path: "TF"},
			{Fix: "DWEEB", Path: "TF"}, {Fix: "CENAK", Path: "TF"}, {Fix: "KORD", Path: "VM", CourseDeg: 270}}},
	},
}

func watsn4Fixes(missing string) contract.Fixes {
	places := map[string]geo.Point{
		"DAIFE": geo.At(41.268889, -85.855278), "WATSN": geo.At(41.283453, -86.035336), "HAUPO": geo.At(41.342575, -86.543100),
		"HULLS": geo.At(41.656667, -86.793333), "DWEEB": geo.At(41.865833, -86.829444), "CENAK": geo.At(41.996111, -86.975278),
	}
	return contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		at, found := places[ident]
		return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, found && ident != missing, nil
	})
}

// onWATSN4 is an arrival for 28C, handed over on the WATSN4, where the recording has it.
func onWATSN4(latitude, longitude, track, altitudeFt, knots float64) *flownOn {
	a := ohareArrival(0, 0, track, altitudeFt)
	own := &a.input.World.Ownship
	own.LatitudeDeg, own.LongitudeDeg, own.GroundspeedKts, own.IndicatedAirspeedKts = latitude, longitude, knots, knots
	a.input.World.ObservedAt = a.input.OccurredAt
	a.state.Vectoring, a.state.AltimeterGiven = nil, true
	a.state.HandedArrival, a.state.HandedArrivalAt = "WATSN4", "KORD"
	a.m.fixes = watsn4Fixes("")
	a.m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KORD", Country: "United States", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, ElevationFt: 680,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: 3, MagneticVariationKnown: true, Procedures: []contract.Procedure{ils28C, watsn4}}, true, nil
	})
	return a
}

func (a *flownOn) milesOut() float64 {
	field, own := geo.At(41.9786, -87.9048), a.input.World.Ownship
	return field.DistanceNM(own.Position())
}

// rpa3454 is RPA3454 at a simulated O'Hare when its instructions after the check-in had
// been read back: 681 seconds late, past the field and flying west.
func rpa3454() *flownOn { return since(onWATSN4(41.9435, -88.6699, 266, 16700, 410), 89*time.Second) }

// skw4739 is SKW4739 there, 596 seconds late.
func skw4739() *flownOn { return since(onWATSN4(41.9437, -88.6592, 266, 17200, 420), 164*time.Second) }

// since is an arrival seen flying straight on for that long.
func since(a *flownOn, straight time.Duration) *flownOn {
	a.state.Straight = &Straight{HeadingDeg: a.input.World.Ownship.HeadingDeg, Since: a.input.OccurredAt.Add(-straight)}
	return a
}

// broughtBack flies it on, straight, until it is given vectors, and is how far out it
// then was; false when it is given none in the time.
func (a *flownOn) broughtBack(t *testing.T, length time.Duration, each ...func()) (float64, bool) {
	t.Helper()
	for range int(length / (10 * time.Second)) {
		a.goesOn(t, 10*time.Second, each...)
		if a.state.Vectoring != nil {
			return a.milesOut(), true
		}
	}
	return a.milesOut(), false
}

func TestAnArrivalPastItsArrivalAndFlyingAwayIsBroughtBack(t *testing.T) {
	for name, a := range map[string]*flownOn{
		"RPA3454": rpa3454(),
		"SKW4739": skw4739(),
	} {
		t.Run(name, func(t *testing.T) {
			miles, back := a.broughtBack(t, 5*time.Minute)
			require.True(t, back, "%.0f miles out", miles)
			assert.Greater(t, miles, float64(vectorsStartNM))
			assert.Less(t, miles, float64(routeStartNM))
			require.NotNil(t, a.state.Assigned)
			assert.InDelta(t, 90, a.state.Assigned.HeadingTrueDeg, 30, "back to the downwind")
			assert.Equal(t, "I28C", a.state.Vectoring.Ident)
		})
	}
}

func TestAnArrivalIsLeftToFlyWhatItIsFlying(t *testing.T) {
	climbing := func(a *flownOn) { a.input.World.Ownship.VerticalSpeedFpm = 1800 }
	for name, c := range map[string]struct {
		from *flownOn
		but  func(*flownOn)
	}{
		"on its arrival, toward the field":      {from: onWATSN4(42.0500, -86.9000, 266, 18000, 200)},
		"on its arrival, along the lake":        {from: onWATSN4(41.45, -86.70, 340, 18000, 200)},
		"on the way to join it, away from here": {from: onWATSN4(41.89, -87.21, 124, 9800, 200)},
		"on the published missed":               {from: rpa3454(), but: func(a *flownOn) { a.state.OnMissed = true }},
		"handed back by Tower":                  {from: rpa3454(), but: func(a *flownOn) { a.state.MissedPending = true }},
		"climbing away":                         {from: rpa3454(), but: climbing},
		"bound for another field": {from: rpa3454(), but: func(a *flownOn) {
			a.m.plans = contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
				return contract.FlightPlan{Origin: "KMDT", Destination: "KMKE", Route: "WATSN4"}, true, nil
			})
		}},
		"on an arrival that cannot be drawn": {from: rpa3454(), but: func(a *flownOn) { a.m.fixes = watsn4Fixes("HULLS") }},
		"already out of reach":               {from: onWATSN4(41.90, -89.35, 266, 4000, 250)},
	} {
		t.Run(name, func(t *testing.T) {
			if c.but != nil {
				c.but(c.from)
			}
			miles, back := c.from.broughtBack(t, 4*time.Minute)
			assert.False(t, back, "%.0f miles out", miles)
		})
	}
}

// In a hold it flies away from the field for a leg at a time, and is left there.
func TestAnArrivalInAHoldIsNotVectored(t *testing.T) {
	a := onWATSN4(41.94, -88.75, 266, 12000, 230)
	own := &a.input.World.Ownship
	flown := 0
	_, back := a.broughtBack(t, 20*time.Minute, func() {
		// Legs of a minute and a half, and turns of a minute.
		flown += 10
		if leg := flown % 150; leg == 0 || leg > 90 {
			own.HeadingDeg += 30
			if own.HeadingDeg >= 360 {
				own.HeadingDeg -= 360
			}
			own.GroundTrackDeg = own.HeadingDeg
		}
	})
	assert.False(t, back)
	assert.InDelta(t, 40, a.milesOut(), 10, "still where it held")
}

// highWest is ground west of the field that asks for one altitude, and next to none
// anywhere else.
type highWest int

func (g highWest) Ground(_ context.Context, path []geo.Point) (float64, bool, error) {
	for _, at := range path {
		if at.LongitudeDeg < -88.1 {
			return float64(g) - 1000, true, nil
		}
	}
	return 700, true, nil
}

func (g highWest) Minimum(ctx context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	highest, _, err := g.Ground(ctx, query.Path)
	return contract.TerrainMinimum{AltitudeFt: int(highest) + 1000, Basis: contract.TerrainMesh, At: query.Path[0]}, err
}

// The way back is no lower than the ground under it asks for, as any vector is.
func TestTheWayBackIsAboveTheGround(t *testing.T) {
	a := rpa3454()
	a.m.terrain = highWest(9000)
	_, back := a.broughtBack(t, 5*time.Minute)
	require.True(t, back)
	assert.Equal(t, 9000, a.state.Assigned.AltitudeFt)
}
