package approach

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// These tests ask whether there is a gap on Toronto's 33L final behind a B738
// that is not a participant, and so counts whoever flies it.

// ws640 is a B738 level at 3,172 feet, placed and tracking as given.
func ws640(latitude, longitude, trackDeg float64) contract.Track {
	return contract.Track{
		ID: "61253", Callsign: "WS640", AircraftType: "B738",
		LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: 3172,
		GroundTrackDeg: trackDeg, GroundspeedKts: 250,
	}
}

// final33L is Toronto's 33L final from its apt.dat thresholds.
func final33L(t *testing.T) final {
	t.Helper()
	threshold := contract.RunwayEnd{Ident: "33L", LatitudeDeg: 43.6679725, LongitudeDeg: -79.6290810}
	far := contract.RunwayEnd{Ident: "15R", LatitudeDeg: 43.6860582, LongitudeDeg: -79.6527035}
	thresholdPosition := threshold.Position()
	east, north := thresholdPosition.OffsetMeters(far.Position())
	length := math.Hypot(east, north)
	require.Positive(t, length)
	f := final{
		runway: "33L", thresholdLat: threshold.LatitudeDeg, thresholdLon: threshold.LongitudeDeg,
		unitEast: east / length, unitNorth: north / length,
	}
	f.trueCourse = math.Mod(math.Atan2(f.unitEast, f.unitNorth)*180/math.Pi+360, 360)
	return f
}

// The turn onto the localizer waits while another aircraft is turning onto the
// same final two miles away.
func TestTheTurnOnWaitsForAGapOnFinal(t *testing.T) {
	f := final33L(t)
	ac122 := contract.AircraftState{
		LatitudeDeg: 43.5032909, LongitudeDeg: -79.3416141, AltitudeFtMSL: 3128,
		HeadingDeg: 210.9, GroundspeedKts: 240,
	}
	input := contract.Input{World: contract.WorldView{
		Ownship: ac122,
		Tracks:  []contract.Track{ws640(43.4861488, -79.3449326, 21.4)},
	}}
	traffic, gap, crowded := f.gapAhead(gapPicture{Input: input})
	require.True(t, crowded)
	assert.Equal(t, "WS640", traffic.Callsign)
	assert.Less(t, gap, finalGapNM)

	// Five miles ahead on the final is room enough.
	out, _ := f.position(ac122.LatitudeDeg, ac122.LongitudeDeg)
	ws640Clear := ws640(0, 0, f.trueCourse)
	ws640Clear.LatitudeDeg, ws640Clear.LongitudeDeg = pointOut(f, out-5)
	input.World.Tracks = []contract.Track{ws640Clear}
	_, _, crowded = f.gapAhead(gapPicture{Input: input})
	assert.False(t, crowded)

	// One established on the parallel 33R final is another runway's.
	parallel := ws640(0, 0, f.trueCourse)
	parallel.LatitudeDeg, parallel.LongitudeDeg = pointBeside(f, out-1, 1.0)
	input.World.Tracks = []contract.Track{parallel}
	_, _, crowded = f.gapAhead(gapPicture{Input: input})
	assert.False(t, crowded)
}

// Height is no gap between two arrivals at the same distance out for one
// runway: it is gone by the threshold.
func TestHeightIsNoGapBetweenTwoArrivalsToOneRunway(t *testing.T) {
	f := final33L(t)
	at := func(out, left, altitude, turn float64) contract.AircraftState {
		lat, lon := pointBeside(f, out, left)
		return contract.AircraftState{LatitudeDeg: lat, LongitudeDeg: lon, AltitudeFtMSL: altitude,
			HeadingDeg: math.Mod(f.trueCourse+turn+360, 360), GroundspeedKts: 210}
	}
	track := func(a contract.AircraftState) contract.Track {
		return contract.Track{ID: "other", LatitudeDeg: a.LatitudeDeg, LongitudeDeg: a.LongitudeDeg,
			AltitudeFtMSL: a.AltitudeFtMSL, GroundTrackDeg: a.HeadingDeg, GroundspeedKts: a.GroundspeedKts}
	}
	crowded := func(own contract.AircraftState, other contract.Track) bool {
		_, _, found := f.gapAhead(gapPicture{Input: contract.Input{World: contract.WorldView{Ownship: own, Tracks: []contract.Track{other}}}})
		return found
	}
	high, low := at(27, 1.5, 7800, 20), at(27.5, -2, 3000, -40)
	assert.True(t, crowded(high, track(low)), "the one below is landing here too")
	assert.True(t, crowded(low, track(high)), "and so is the one above")

	over := track(at(8, 0, 9000, 0))
	assert.False(t, crowded(at(8, 1, 3000, 20), over), "far too high to be landing from there")
	departure := track(at(8, 0, 6000, 0))
	departure.VerticalSpeedFpm = 2000
	assert.False(t, crowded(at(8, 1, 3000, 20), departure), "climbing")
}

// pointOut is a point on the extended centreline, miles out.
func pointOut(f final, miles float64) (float64, float64) {
	return pointBeside(f, miles, 0)
}

// pointBeside is a point miles out and leftNM to the left of the centreline.
func pointBeside(f final, miles, leftNM float64) (float64, float64) {
	threshold := geo.At(f.thresholdLat, f.thresholdLon)
	out := threshold.Ahead(math.Mod(f.trueCourse+180, 360), miles*3600, time.Second)
	beside := out.Ahead(math.Mod(f.trueCourse+270, 360), leftNM*3600, time.Second)
	return beside.LatitudeDeg, beside.LongitudeDeg
}
