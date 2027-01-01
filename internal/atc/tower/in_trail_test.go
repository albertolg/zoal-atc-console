package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// finalTo25 is an arrival miles out on the 25 final, with another gap miles
// ahead of it on the same final.
func finalTo25(miles, gap float64) contract.WorldView {
	own, ahead := alongRunway25(-miles*1852), alongRunway25(-(miles-gap)*1852)
	return contract.WorldView{
		Ownship: contract.AircraftState{LatitudeDeg: own[0], LongitudeDeg: own[1], AltitudeFtMSL: 374 + miles*318,
			HeadingDeg: course25, GroundspeedKts: 140},
		Tracks: []contract.Track{{
			ID: "ahead", Callsign: "SKW5390", AircraftType: "E75L", Class: contract.TrackParticipant,
			LatitudeDeg: ahead[0], LongitudeDeg: ahead[1], AltitudeFtMSL: 374 + (miles-gap)*318,
			GroundTrackDeg: course25, GroundspeedKts: 140, Motion: contract.MotionMoving,
		}},
	}
}

func continuing(t *testing.T, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h, _ := ottawa(t, judging("inbound_report", 0.95, map[string]string{"runway": "25", "position": "final", "request": "full_stop"}))
	said, err := h.World(world).Pilot(context.Background(), "inbound runway two five")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	require.Contains(t, said.Transmission.Text, "continue")
	return h
}

// An arrival 0.4 miles behind another at the same speed will not have the runway
// in time, and is sent around as soon as that is seen.
func TestAnArrivalTooCloseBehindAnotherGoesAroundEarly(t *testing.T) {
	h := continuing(t, finalTo25(9, 1.5))

	far, err := h.World(finalTo25(8.5, 1.1)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, far.Transmission, "a mile may be enough")

	sent, err := h.World(finalTo25(8, 0.4)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Equal(t, "TEST123, go around, landing traffic. Go around.", sent.Transmission.Text)
	assert.Equal(t, contract.CategorySafetyAlert, sent.Transmission.Category)
	assert.True(t, towerState(t, h).GoAroundIssued)
}

// One the aircraft ahead is flying away from is told to continue until three
// miles, in case the spacing opens, and is then sent around.
func TestAnArrivalTheOneAheadIsLeavingBehindIsGivenUntilThreeMiles(t *testing.T) {
	opening := func(miles, gap float64) contract.WorldView {
		view := finalTo25(miles, gap)
		view.Ownship.GroundspeedKts, view.Tracks[0].GroundspeedKts = 120, 160
		return view
	}
	h := continuing(t, opening(5, 0.6))

	far, err := h.World(opening(4, 0.8)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, far.Transmission, "the gap may still open")

	sent, err := h.World(opening(2.9, 0.9)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "go around")
}

func TestAnArrivalWithRoomBehindAnotherContinues(t *testing.T) {
	h := continuing(t, finalTo25(5, 2.5))

	still, err := h.World(finalTo25(2.9, 2.5)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)
	assert.False(t, towerState(t, h).GoAroundIssued)
}

// A taxi that goes round the end of the runway is never seen on it. The
// crossing still ends once the aircraft has gone, and the runway comes back.
func TestACrossingNeverSeenOnTheRunwayEndsOnceTheAircraftHasGone(t *testing.T) {
	h, runways := ottawa(t, judging("contact", 0.95, nil))
	// 280 metres past the threshold of 25, on the way round it.
	past := func(meters float64) contract.WorldView {
		at := alongRunway25(-meters)
		return contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: at[0], LongitudeDeg: at[1], OnGround: true}}
	}
	h.World(past(280))
	_, err := h.Coordination(context.Background(), lentToCross("25", "14"))
	require.NoError(t, err)
	checksIn(t, h)
	_, held := runways.held("CYOW", "07/25")
	require.True(t, held)

	for _, meters := range []float64{280, 320, 420} {
		waiting, err := h.World(past(meters)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Equal(t, "tower_crossing_not_started", waiting.NoActionReason, "%v metres", meters)
	}

	gone, err := h.World(past(500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, held = runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway comes back")
	require.NotNil(t, gone.Transmission)
	assert.Contains(t, gone.Transmission.Text, "contact Ground")
}

// At O'Hare AAL1792 was cleared across 22L on a taxi that goes round the end of
// it. It came within 82 metres, past the threshold, and stopped 250 metres off
// on the side it started from. Tower held 22L for it for two hours.
func TestACrossingThatGoesRoundTheEndEndsBesideTheRunway(t *testing.T) {
	h, runways := ottawa(t, judging("contact", 0.95, nil))
	off := beside25
	seen := func(along, side float64) string {
		result, err := h.World(off(along, side)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return result.NoActionReason
	}
	h.World(off(-117, 254))
	_, err := h.Coordination(context.Background(), lentToCross("25", "14"))
	require.NoError(t, err)
	checksIn(t, h)
	_, held := runways.held("CYOW", "07/25")
	require.True(t, held)

	assert.Equal(t, "tower_crossing_not_started", seen(60, 250), "beside it on the way up to it, it may still cross")
	assert.Equal(t, "tower_crossing_not_started", seen(-85, 207))
	assert.Equal(t, "tower_crossing_going_round_the_end", seen(-26, 83))
	assert.Equal(t, "tower_crossing_not_started", seen(-26, 83), "past the end, it may be waiting there")
	assert.Equal(t, "tower_crossing_not_started", seen(47, 142))
	_, held = runways.held("CYOW", "07/25")
	require.True(t, held, "not clear of it yet")

	gone, err := h.World(off(157, 251)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, held = runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway comes back")
	require.NotNil(t, gone.Transmission)
	assert.Contains(t, gone.Transmission.Text, "contact Ground")
}

// beside25 is a place this far down runway 25 from its threshold, and this far to
// one side of it.
func beside25(along, side float64) contract.WorldView {
	at := alongRunway25(along)
	heading := bearing("threshold25", "threshold07") * math.Pi / 180
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg:  at[0] - math.Sin(heading)*side/111_195,
		LongitudeDeg: at[1] + math.Cos(heading)*side/(111_195*math.Cos(at[0]*math.Pi/180)), OnGround: true,
	}}
}

// RPA4393 at O'Hare went round the end of 22L on a taxiway that is never nearer
// it than 246 metres, to the hold line of the runway it was departing from.
func TestACrossingRoundTheEndEndsAtTheHoldLineOfTheRunwayItIsTaxiingTo(t *testing.T) {
	h, runways := roundTheEndOf25(t, "14")

	report := func(view contract.WorldView) string {
		out, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return out.NoActionReason
	}
	assert.Equal(t, "tower_crossing_not_started", report(beside25(-92, 232)))
	moving := beside25(76, 265)
	moving.Ownship.GroundspeedKts = 15
	assert.Equal(t, "tower_crossing_not_started", report(moving), "it may be going past the line")
	assert.Equal(t, "tower_crossing_not_started", report(beside25(400, 265)), "stopped, and not at its line")
	_, held := runways.held("CYOW", "07/25")
	require.True(t, held)

	report(beside25(76, 265))
	_, held = runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway comes back")
}

// Gate B14 is not runway 14, and its line is not where a taxi to the gate ends. This
// one is turned toward 25 and may still be going to cross it.
func TestACrossingRoundTheEndToAGateDoesNotEndAtTheLineOfARunwayWithItsNumber(t *testing.T) {
	h, runways := roundTheEndOf25(t, "B14")
	view := beside25(76, 265)
	view.Ownship.HeadingDeg = 180

	out, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "tower_crossing_not_started", out.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
}

// roundTheEndOf25 is an aircraft on its way to the destination, cleared across 25 from
// past its end. A line for 14 is beside the runway.
func roundTheEndOf25(t *testing.T, destination string) (*scenario.Harness, *authority) {
	t.Helper()
	field, line := cyow(), beside25(76, 265).Ownship
	field.Nodes = append(field.Nodes, contract.SurfaceNode{
		ID: "line for 14", Kind: contract.SurfaceRunwayHold, Runway: "14/32",
		LatitudeDeg: line.LatitudeDeg, LongitudeDeg: line.LongitudeDeg,
	})
	runways := newAuthority()
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: judging("contact", 0.95, nil), Runways: runways, Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	h.World(beside25(-164, 275))
	_, err := h.Coordination(context.Background(), lentToCross("25", destination))
	require.NoError(t, err)
	checksIn(t, h)
	return h, runways
}
