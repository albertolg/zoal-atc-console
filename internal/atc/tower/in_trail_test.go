package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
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

// Into Los Angeles on 8 December DAL996 flew the final 0.4 miles behind
// SKW5390 and was sent around over the threshold (T55).
func TestAnArrivalTooCloseBehindAnotherGoesAroundAtThreeMiles(t *testing.T) {
	h := continuing(t, finalTo25(5, 0.4))

	far, err := h.World(finalTo25(4, 0.4)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, far.Transmission, "the gap may still open")

	sent, err := h.World(finalTo25(2.9, 0.4)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Equal(t, "TEST123, go around, landing traffic. Go around.", sent.Transmission.Text)
	assert.Equal(t, contract.CategorySafetyAlert, sent.Transmission.Category)
	assert.True(t, towerState(t, h).GoAroundIssued)
}

func TestAnArrivalWithRoomBehindAnotherContinues(t *testing.T) {
	h := continuing(t, finalTo25(5, 2.5))

	still, err := h.World(finalTo25(2.9, 2.5)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)
	assert.False(t, towerState(t, h).GoAroundIssued)
}

// At Long Beach the taxi to 30 goes round the end of 26L, so the aircraft
// cleared across it was never on it, and Tower held it and the runway for two
// hours (T56, #1402).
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
