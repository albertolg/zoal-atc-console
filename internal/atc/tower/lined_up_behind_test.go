package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// linedUpAt is the world of a departure lined up and waiting this far down
// runway 25, with another aircraft stopped on the runway at `other` metres.
func linedUpAt(own, other float64, otherFlight string) contract.WorldView {
	at := alongRunway25(own)
	there := alongRunway25(other)
	return contract.WorldView{
		Ownship: contract.AircraftState{LatitudeDeg: at[0], LongitudeDeg: at[1], OnGround: true},
		Tracks: []contract.Track{{
			ID: otherFlight, FlightID: otherFlight, Callsign: "SWA4914", Class: contract.TrackParticipant,
			LatitudeDeg: there[0], LongitudeDeg: there[1], OnGround: true,
			Motion: contract.MotionStopped, GroundTrackDeg: course25,
		}},
	}
}

// linedUp is a departure told to line up and wait on 25, read back.
func linedUp(t *testing.T) (*scenario.Harness, context.Context) {
	t.Helper()
	h, _ := ottawa(t, readyThenReadsBack("25"))
	h.World(rollingOn(at("holdshort25", true), "JZA123"))
	lined, err := h.Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.Contains(t, lined.Transmission.Text, "line up and wait")
	readsBackLineUp(t, h)
	return h, context.Background()
}

// At San Diego three departures were lined up on 27, each saw the others on
// the runway, and none was cleared for takeoff for eleven minutes while every
// arrival went around. An aircraft lined up behind this one is not in the way
// of its takeoff roll; one ahead of it still is.
func TestALinedUpDepartureIsNotHeldByTheOneBehindIt(t *testing.T) {
	h, ctx := linedUp(t)

	ahead, err := h.World(linedUpAt(200, 600, "ai:ahead")).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, ahead.Transmission, "the aircraft ahead is in the way")
	assert.Equal(t, "tower_line_up_runway_still_occupied", ahead.NoActionReason)

	behind, err := h.World(linedUpAt(200, 60, "ai:behind")).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, behind.Transmission, behind.NoActionReason)
	assert.Contains(t, behind.Transmission.Text, "cleared for takeoff")
}

// Two lined up at the same spot cannot each wait for the other: the flight ID
// decides which goes first, and the other waits for it.
func TestOfTwoLinedUpTogetherExactlyOneGoes(t *testing.T) {
	h, ctx := linedUp(t)
	first, err := h.World(linedUpAt(200, 205, "")).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "tower_line_up_runway_still_occupied", first.NoActionReason, "an empty ID sorts first")

	second, err := h.World(linedUpAt(200, 205, "~")).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, second.Transmission, second.NoActionReason)
	assert.Contains(t, second.Transmission.Text, "cleared for takeoff")
}
