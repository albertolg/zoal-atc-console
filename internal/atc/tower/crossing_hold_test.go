package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const crossingCancelled = "TEST123, cancel crossing clearance, hold position, hold short of runway two five."

// reportAfter is a position report this long after the last thing that happened.
func reportAfter(t *testing.T, h *scenario.Harness, wait time.Duration) atcruntime.Result {
	t.Helper()
	h.Advance(wait)
	result, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result
}

func delivered(t *testing.T, h *scenario.Harness, id string, heard bool) {
	t.Helper()
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: id, Delivered: heard, Reason: "aircraft_not_listening"})
	require.NoError(t, err)
}

func held25(runways *authority) bool {
	standing, held := runways.held("CYOW", "07/25")
	return held && standing.Purpose == "crossing"
}

// atTheLine is an aircraft first at its hold line, cleared across 25.
func atTheLine(t *testing.T) (*scenario.Harness, *authority, contract.AircraftState) {
	t.Helper()
	own := besideRunway25(185, 130)
	h, runways, said := crossing25(t, own)
	require.Contains(t, said, "cross runway two five")
	return h, runways, own
}

// cancelledAtTheLine is that aircraft not going, until its crossing is cancelled.
func cancelledAtTheLine(t *testing.T) (*scenario.Harness, *authority, string) {
	t.Helper()
	h, runways, _ := atTheLine(t)
	require.Nil(t, reportAfter(t, h, 80*time.Second).Transmission)
	cancelled := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, cancelled.Transmission, "it had the runway twice and did not go")
	require.Equal(t, crossingCancelled, cancelled.Transmission.Text)
	return h, runways, cancelled.Transmission.ID
}

// At O'Hare FFT1596 kept its crossing of 28R for 71 minutes after the hold on the
// runway ran out, and three others were cleared across meanwhile.
func TestACrossingThatDoesNotStartIsRenewedOnceAndThenCancelled(t *testing.T) {
	h, runways, _ := atTheLine(t)
	first, _ := runways.held("CYOW", "07/25")

	renewed := reportAfter(t, h, 80*time.Second)
	assert.Nil(t, renewed.Transmission)
	assert.Equal(t, "tower_crossing_runway_held_again", renewed.Outcome.NoActionReason)
	again, _ := runways.held("CYOW", "07/25")
	assert.True(t, again.Until.After(first.Until))

	cancelled := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, cancelled.Transmission)
	assert.Equal(t, crossingCancelled, cancelled.Transmission.Text)
	assert.True(t, held25(runways), "still held while the pilot is told")
	reportAfter(t, h, 5*time.Second)
	assert.True(t, held25(runways), "not heard yet")

	delivered(t, h, cancelled.Transmission.ID, true)
	assert.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
	assert.False(t, held25(runways), "heard, and still stopped")
}

// It had the runway and did not go, so others get a turn before it is cleared again.
func TestACancelledCrossingIsClearedAgainWithoutCalling(t *testing.T) {
	h, runways, id := cancelledAtTheLine(t)
	delivered(t, h, id, true)
	reportAfter(t, h, 5*time.Second)
	assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission)
	assert.False(t, held25(runways))

	again := reportAfter(t, h, 2*time.Minute)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cross runway two five")
	assert.True(t, held25(runways))
}

func TestACrossingThatCanNoLongerBeGivenIsCancelledAtOnce(t *testing.T) {
	h, runways, own := atTheLine(t)
	ahead := besideRunway25(120, 130)
	h.World(stoppedAt(contract.WorldView{Ownship: own}, [2]float64{ahead.LatitudeDeg, ahead.LongitudeDeg}, "SKW3841"))

	cancelled := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, cancelled.Transmission)
	assert.Equal(t, crossingCancelled, cancelled.Transmission.Text)
	delivered(t, h, cancelled.Transmission.ID, true)
	reportAfter(t, h, 5*time.Second)
	assert.False(t, held25(runways))

	h.World(contract.WorldView{Ownship: own})
	again := reportAfter(t, h, 5*time.Second)
	require.NotNil(t, again.Transmission, "nothing to wait for once it can go")
	assert.Contains(t, again.Transmission.Text, "cross runway two five")
}

func TestACancelledCrossingNotDeliveredIsSaidAgain(t *testing.T) {
	h, runways, id := cancelledAtTheLine(t)
	delivered(t, h, id, false)
	again := reportAfter(t, h, 5*time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, crossingCancelled, again.Transmission.Text)
	assert.True(t, held25(runways), "not heard, so nobody else has it")

	// Never heard, and never moved: the runway is not kept for ever, and the
	// pilot is still told.
	delivered(t, h, again.Transmission.ID, false)
	third := reportAfter(t, h, 2*time.Minute)
	require.NotNil(t, third.Transmission)
	assert.Equal(t, crossingCancelled, third.Transmission.Text)
	assert.False(t, held25(runways))
	delivered(t, h, third.Transmission.ID, false)
	fourth := reportAfter(t, h, 5*time.Second)
	require.NotNil(t, fourth.Transmission, "and not cleared again before it has heard")
	assert.Equal(t, crossingCancelled, fourth.Transmission.Text)
}

func TestACrossingAircraftOnTheMoveIsNotCancelled(t *testing.T) {
	h, runways, own := atTheLine(t)
	own.GroundspeedKts = 8
	h.World(contract.WorldView{Ownship: own})
	for range 4 {
		assert.Nil(t, reportAfter(t, h, 80*time.Second).Transmission)
		assert.True(t, held25(runways))
	}
}

// Cancelled as it began to move: it is on the runway, so the crossing is watched to
// its end, whether or not the runway had already gone back.
func TestACancelledCrossingThatWentAnywayIsWatchedAcross(t *testing.T) {
	for name, wait := range map[string]time.Duration{"held": 5 * time.Second, "gone back": 2 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			h, runways, id := cancelledAtTheLine(t)
			delivered(t, h, id, false)
			reportAfter(t, h, wait)
			require.Equal(t, name == "held", held25(runways))

			on := besideRunway25(185, 10)
			on.GroundspeedKts = 15
			h.World(contract.WorldView{Ownship: on})
			assert.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
			assert.True(t, held25(runways))

			over := besideRunway25(185, -200)
			over.GroundspeedKts = 15
			h.World(contract.WorldView{Ownship: over})
			sent := reportAfter(t, h, 5*time.Second)
			require.NotNil(t, sent.Transmission)
			assert.Contains(t, sent.Transmission.Text, "contact Ground")
			assert.False(t, held25(runways))
		})
	}
}

// A runway already somebody else's is not claimed, and the crossing is still cancelled.
func TestACrossingWhoseRunwayWentToAnotherIsCancelled(t *testing.T) {
	h, runways, _ := atTheLine(t)
	require.NoError(t, runways.Release(t.Context(), "CYOW", "07/25", towerFlight(t, runways)))
	runways.givenTo("flight-arriving", "07/25", "arrival")

	cancelled := reportAfter(t, h, 3*time.Minute)
	require.NotNil(t, cancelled.Transmission)
	assert.Equal(t, crossingCancelled, cancelled.Transmission.Text)
	standing, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	assert.Equal(t, "flight-arriving", standing.FlightID)
	assert.Empty(t, towerState(t, h).HoldsPavement)
}

func towerFlight(t *testing.T, runways *authority) string {
	t.Helper()
	standing, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	return standing.FlightID
}

func TestTheCancellationIsReadBackByButton(t *testing.T) {
	h, _, id := cancelledAtTheLine(t)
	menu, _, err := h.Menu(t.Context())
	require.NoError(t, err)
	_, expected := menu.Expected()
	assert.False(t, expected, "it is cleared again without calling")

	delivered(t, h, id, true)
	key, owed := h.ReadbackKey(t.Context())
	require.True(t, owed)
	_, err = h.Press(t.Context(), key)
	require.NoError(t, err)
	assert.True(t, towerState(t, h).Crossing.Cancelled.ReadBack)
}

// The console's own aircraft stops for the cancellation, and goes when cleared again.
func TestTheSimulatedPilotObeysACancelledCrossing(t *testing.T) {
	h, _, _ := atTheLine(t)
	reportAfter(t, h, 80*time.Second)
	cancelled := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, cancelled.Transmission)

	start := motion.At(45.32, -75.66)
	route := []motion.Point{motion.Destination(start, 90, 0.2), motion.Destination(start, 90, 0.4)}
	flight := motion.Parked(start, 90, 374, motion.Performance{})
	flight.Taxi(route, route[:1])
	cross := []contract.Element{contract.OnRunway(contract.ElementCrossRunway, "25")}
	flight.Obey(cross, "CYOW", nil)
	flight.Obey(cancelled.Transmission.Elements, "CYOW", nil)
	taxis := func() {
		for range 300 {
			flight.Advance(1)
		}
	}
	taxis()
	assert.Less(t, motion.DistanceNM(start, flight.State.Position), 0.05, "it has not gone")
	flight.Obey(cross, "CYOW", nil)
	taxis()
	assert.Greater(t, motion.DistanceNM(start, flight.State.Position), 0.35)
}
