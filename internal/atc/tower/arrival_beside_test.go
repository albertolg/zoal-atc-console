package tower_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// worksAtlantaNorth is 26L and 26R, 1,005 feet apart, with a departure lined up on 26L.
func worksAtlantaNorth(t *testing.T) *ohareTower {
	o := worksOHare(t, &published{board: board{}, field: "KATL"})
	o.field = parallels("KATL", "Atlanta",
		contract.RunwayEnd{Ident: "08L", LatitudeDeg: 33.6495389, LongitudeDeg: -84.4390426},
		contract.RunwayEnd{Ident: "26R", LatitudeDeg: 33.6495457, LongitudeDeg: -84.4094375},
		contract.RunwayEnd{Ident: "08R", LatitudeDeg: 33.6467886, LongitudeDeg: -84.4383850},
		contract.RunwayEnd{Ident: "26L", LatitudeDeg: 33.6467982, LongitudeDeg: -84.4055122},
	)
	o.airport.ElevationFt = 1026
	return o.lined("DAL1", "26L")
}

// lands puts an arrival so many miles from a threshold, or past it, on a three degree path.
func (o *ohareTower) lands(id, runway string, miles float64) {
	strip, _ := o.field.FindRunway(runway)
	threshold, _ := strip.End(runway)
	far := strip.Ends[0]
	if far.Ident == threshold.Ident {
		far = strip.Ends[1]
	}
	begins := threshold.Position()
	course := begins.BearingTo(far.Position())
	at := begins.Destination(course+180, miles)
	if miles < 0 {
		at = begins.Destination(course, -miles)
	}
	o.flies(id, at.LatitudeDeg, at.LongitudeDeg, o.airport.ElevationFt+50+318*max(0, miles), course, 140)
}

// No report of visual weather. An arrival to the runway beside holds the departure from two
// miles, and what it flies before the roll begins, until it is down. The next, three miles
// behind it, does not: a stream of them leaves it a gap each time.
func TestADepartureGoesBetweenTwoArrivalsToTheRunwayBesideIt(t *testing.T) {
	for name, scene := range map[string]struct {
		works         func(*testing.T) *ohareTower
		flight, lands string
	}{
		"Atlanta, 26L beside 26R": {worksAtlantaNorth, "DAL1", "26R"},
		"Denver, 34L beside 34R": {func(t *testing.T) *ohareTower {
			return worksDenver(t, board{"UAL1": "CONNR8"}).lined("UAL1", "34L")
		}, "UAL1", "34R"},
	} {
		t.Run(name, func(t *testing.T) {
			o := scene.works(t)
			o.lands("AAL1", scene.lands, 2.4)
			require.Contains(t, o.says(scene.flight, true), "line up and wait")
			readsBackLineUp(t, o.flights[scene.flight].h)

			for _, miles := range []float64{1.5, 0.5, 0.1, -0.05} {
				o.lands("AAL1", scene.lands, miles)
				o.lands("AAL2", scene.lands, miles+3)
				assert.Empty(t, o.says(scene.flight, false), "%.2f miles out", miles)
			}
			o.lands("AAL1", scene.lands, -0.3)
			o.flights["AAL1"].track.OnGround = true
			o.lands("AAL2", scene.lands, 2.7)
			assert.Contains(t, o.says(scene.flight, false), "cleared for takeoff")
		})
	}
}

// From the hold line it needs half a minute more, and so a mile more.
func TestADepartureStillToLineUpNeedsALargerGapBesideAnArrival(t *testing.T) {
	for miles, heard := range map[float64]string{3.5: "line up and wait", 3.9: "cleared for takeoff"} {
		o := worksAtlantaNorth(t)
		own := &o.flights["DAL1"].track
		own.LatitudeDeg, own.LongitudeDeg = 33.6461, -84.4056
		o.lands("AAL1", "26R", miles)
		assert.Contains(t, o.says("DAL1", true), heard, "%.1f miles out", miles)
	}
}

// The distance 5-8-5 asks for between two runways turns on which threshold is the nearer.
func TestAnArrivalToAParallelFarEnoughAwayDoesNotHoldADeparture(t *testing.T) {
	const cleared, held = "cleared for takeoff", "line up and wait"
	for name, scene := range map[string]struct {
		apartFt, fartherFt float64
		heard              string
	}{
		"even, 2,499 feet as drawn":     {2499, 0, cleared},
		"even, 2,450":                   {2450, 0, held},
		"Denver's 34R from 34L":         {2589, 4435, held},
		"as far on, 3,450 feet":         {3450, 4435, cleared},
		"nearer, 2,000 feet":            {2000, -2600, cleared},
		"nearer by too little":          {2000, -2000, held},
		"a mile and a half to the side": {9000, 0, cleared},
	} {
		t.Run(name, func(t *testing.T) {
			o := worksOHare(t, &published{board: board{}, field: "KTST"})
			start := geo.At(40, -100)
			beside := start.Destination(90, scene.apartFt/6076.12)
			if scene.fartherFt >= 0 {
				beside = beside.Destination(0, scene.fartherFt/6076.12)
			} else {
				beside = beside.Destination(180, -scene.fartherFt/6076.12)
			}
			end := func(ident string, at geo.Point) contract.RunwayEnd {
				return contract.RunwayEnd{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
			}
			o.field = parallels("KTST", "Test",
				end("36L", start), end("18R", start.Destination(0, 1.6)),
				end("36R", beside), end("18L", beside.Destination(0, 1.6)))
			o.lined("N1", "36L")
			o.lands("AAL1", "36R", 2.2)
			assert.Contains(t, o.says("N1", true), scene.heard)
		})
	}
}

// One landing the other way is not beside it.
func TestOnlyAnArrivalTheSameWayIsBesideADeparture(t *testing.T) {
	o := worksAtlantaNorth(t)
	o.lands("AAL1", "08L", 2)
	assert.Contains(t, o.says("DAL1", true), "cleared for takeoff")
}
