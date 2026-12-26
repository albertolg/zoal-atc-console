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
	delivered(t, h, towerState(t, h).Crossing.Issued, true)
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

	// It heard the crossing and never this, so it may still go.
	for range 5 {
		delivered(t, h, again.Transmission.ID, false)
		again = reportAfter(t, h, time.Minute)
		require.NotNil(t, again.Transmission)
		assert.Equal(t, crossingCancelled, again.Transmission.Text)
		assert.True(t, held25(runways))
	}
	delivered(t, h, again.Transmission.ID, true)
	reportAfter(t, h, 5*time.Second)
	assert.False(t, held25(runways))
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
// its end, however long it has not heard that.
func TestACancelledCrossingThatWentAnywayIsWatchedAcross(t *testing.T) {
	for name, wait := range map[string]time.Duration{"soon": 5 * time.Second, "later": 2 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			h, runways, id := cancelledAtTheLine(t)
			delivered(t, h, id, false)
			reportAfter(t, h, wait)
			require.True(t, held25(runways))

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

// heardAndGivenBack is an aircraft that has heard its crossing cancelled, with the
// runway given back.
func heardAndGivenBack(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways, id := cancelledAtTheLine(t)
	delivered(t, h, id, true)
	reportAfter(t, h, 5*time.Second)
	require.False(t, held25(runways))
	return h, runways
}

func beside25At(along, side, knots float64) contract.WorldView {
	at := besideRunway25(along, side)
	at.GroundspeedKts = knots
	return contract.WorldView{Ownship: at}
}

// Heard, and it went all the same: already rolling, or misheard.
func TestACancelledCrossingHeardAndFlownAnywayIsWatchedAcross(t *testing.T) {
	h, runways := heardAndGivenBack(t)
	h.World(beside25At(185, 10, 15))
	assert.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
	assert.True(t, held25(runways), "nobody else is cleared onto it")
	menu, _, err := h.Menu(t.Context())
	require.NoError(t, err)
	assert.False(t, menu.Lists("request_crossing"))
	called, err := h.Pilot(t.Context(), "request crossing runway two five")
	require.NoError(t, err)
	require.NotNil(t, called.Transmission)
	assert.Equal(t, "TEST123, stand by.", called.Transmission.Text, "not cleared across from the middle of it")

	h.World(beside25At(185, -200, 15))
	sent := reportAfter(t, h, 5*time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Ground")
	assert.False(t, held25(runways))
	assert.Nil(t, towerState(t, h).Crossing)
}

// Every report in between missed, and the runway somebody else's by now: it is
// across all the same, and theirs is left alone.
func TestACancelledCrossingSeenOnlyOnTheFarSideIsOver(t *testing.T) {
	h, runways := heardAndGivenBack(t)
	runways.givenTo("flight-arriving", "07/25", "arrival")
	h.World(beside25At(185, 10, 15))
	assert.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
	require.NotNil(t, towerState(t, h).Crossing, "on a runway that is another's: still followed")

	h.World(beside25At(185, -200, 0))
	sent := reportAfter(t, h, time.Minute)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Ground")
	standing, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	assert.Equal(t, "flight-arriving", standing.FlightID)
}

// Calling from the far side before a report has shown it there, it was cleared
// across the runway behind it, and stood there for good.
func TestACallFromTheFarSideIsNotClearedAcrossAgain(t *testing.T) {
	given, givenRunways := heardAndGivenBack(t)
	told, toldRunways, _ := cancelledAtTheLine(t)
	for name, flown := range map[string]struct {
		h       *scenario.Harness
		runways *authority
	}{"given back": {given, givenRunways}, "still held": {told, toldRunways}} {
		t.Run(name, func(t *testing.T) {
			flown.h.World(beside25At(185, -200, 0))
			answered, err := flown.h.Press(t.Context(), "request_crossing")
			require.NoError(t, err)
			require.NotNil(t, answered.Transmission)
			assert.Contains(t, answered.Transmission.Text, "contact Ground")
			assert.False(t, held25(flown.runways))
		})
	}
}

// Cleared from past the end of the runway and still there, it has not gone round.
func TestACancelledCrossingStillPastTheEndHasNotGone(t *testing.T) {
	own := besideRunway25(-31, 142)
	h, runways, said := crossing25(t, own)
	require.Contains(t, said, "cross runway two five")
	delivered(t, h, towerState(t, h).Crossing.Issued, true)
	reportAfter(t, h, 5*time.Second)
	require.Nil(t, reportAfter(t, h, 80*time.Second).Transmission)
	cancelled := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, cancelled.Transmission)
	delivered(t, h, cancelled.Transmission.ID, true)
	for range 3 {
		assert.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
	}
	assert.False(t, held25(runways))
	again := reportAfter(t, h, 2*time.Minute)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cross runway two five")
}

// Cleared across 15 and to hold short of 19, it is this position's to depart when it
// gets there, cancelled or not, seen there or calling from there.
func TestACancelledCrossingToTheDepartureRunwayIsKeptToDepart(t *testing.T) {
	arrived := func(t *testing.T) (*scenario.Harness, *authority) {
		h, runways := washingtonTower(t, judging("contact", 0.95, nil))
		_, err := h.Coordination(t.Context(), lentToCross("15", "19"))
		require.NoError(t, err)
		checksIn(t, h.World(atNational("juliett line for 15", 0)))
		delivered(t, h, towerState(t, h).Crossing.Issued, true)
		reportAfter(t, h, 80*time.Second)
		cancelled := reportAfter(t, h, 80*time.Second)
		require.NotNil(t, cancelled.Transmission)
		require.Contains(t, cancelled.Transmission.Text, "cancel crossing clearance")
		delivered(t, h, cancelled.Transmission.ID, true)
		reportAfter(t, h, 5*time.Second)
		return h.World(atNational("19 line", 0)), runways
	}
	t.Run("seen", func(t *testing.T) {
		h, _ := arrived(t)
		sent := reportAfter(t, h, 5*time.Second)
		coordinated(t, sent.Coordination, "tower.taxi_complete")
		ready, err := h.Press(t.Context(), "ready_departure")
		require.NoError(t, err)
		require.NotNil(t, ready.Transmission)
		assert.Contains(t, ready.Transmission.Text, "runway one niner")
		assert.Contains(t, ready.Transmission.Text, "cleared for takeoff")
	})
	t.Run("called", func(t *testing.T) {
		h, _ := arrived(t)
		answered, err := h.Press(t.Context(), "request_crossing")
		require.NoError(t, err)
		coordinated(t, answered.Coordination, "tower.taxi_complete")
		require.NotNil(t, answered.Transmission)
		assert.Contains(t, answered.Transmission.Text, "go ahead")
		assert.Equal(t, "19", towerState(t, h).ExpectedRunway)
	})
}

// Cancelled, asked for again, and that clearance never played: it goes on the one it
// heard before.
func TestACrossingWithdrawnUndeliveredAndFlownAnywayIsWatchedAcross(t *testing.T) {
	for name, places := range map[string][]contract.WorldView{
		"seen on it":     {beside25At(185, 10, 15), beside25At(185, -200, 15)},
		"seen across it": {beside25At(185, -200, 15)},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := heardAndGivenBack(t)
			again, err := h.Press(t.Context(), "request_crossing")
			require.NoError(t, err)
			require.NotNil(t, again.Transmission)
			require.Contains(t, again.Transmission.Text, "cross runway two five")
			delivered(t, h, again.Transmission.ID, false)
			require.False(t, held25(runways))

			for i, place := range places {
				h.World(place)
				seen := reportAfter(t, h, 5*time.Second)
				if i < len(places)-1 {
					assert.Nil(t, seen.Transmission, "not cleared across from the middle of it")
					assert.True(t, held25(runways))
					continue
				}
				require.NotNil(t, seen.Transmission)
				assert.Contains(t, seen.Transmission.Text, "contact Ground")
				assert.False(t, held25(runways))
			}
		})
	}
}

// minutesApart is an aircraft cleared across 25 at the first place and then seen a
// minute apart at the others, stopped or not, with the rest standing about it.
func minutesApart(t *testing.T, cleared [2]float64, seen [][3]float64, others ...[2]float64) (*scenario.Harness, *authority, []atcruntime.Result) {
	t.Helper()
	h, runways, said := crossing25(t, besideRunway25(cleared[0], cleared[1]))
	require.Contains(t, said, "cross runway two five")
	var results []atcruntime.Result
	for _, at := range seen {
		view := beside25At(at[0], at[1], at[2])
		for _, other := range others {
			standing := besideRunway25(other[0], other[1])
			view = stoppedAt(view, [2]float64{standing.LatitudeDeg, standing.LongitudeDeg}, "SKW5261")
		}
		h.World(view)
		results = append(results, reportAfter(t, h, time.Minute))
	}
	return h, runways, results
}

// At O'Hare, going round the east end of 28R to 22L, with a report about once a
// minute. Stopped in traffic past the end, both were told "cancel crossing clearance,
// hold position", for an aircraft behind them, and stood there for the rest of the run.
func TestACrossingStoppedInTrafficRoundTheEndIsOverNotCancelled(t *testing.T) {
	for name, flown := range map[string]struct {
		cleared [2]float64
		seen    [][3]float64
		others  [][2]float64
	}{
		"UAL2032": {[2]float64{-20, 140}, [][3]float64{{-82, 236, 0}}, [][2]float64{{-21, 141}, {53, 130}, {-164, 294}}},
		"ENY3960": {[2]float64{-21, 141}, [][3]float64{{-62, 149, 9.9}, {-81, 166, 0}}, [][2]float64{{-11, 139}, {54, 106}, {-82, 243}}},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways, results := minutesApart(t, flown.cleared, flown.seen, flown.others...)
			last := len(results) - 1
			for _, result := range results[:last] {
				assert.Nil(t, result.Transmission)
			}
			require.NotNil(t, results[last].Transmission)
			assert.Contains(t, results[last].Transmission.Text, "contact Ground")
			assert.False(t, held25(runways))
			assert.Nil(t, towerState(t, h).Crossing)
		})
	}
}

// Stopped in traffic nearer than that, it has still started. The runway stays held, and
// the one behind it, nearer the runway, is not ahead of it.
func TestACrossingThatHasLeftItsPlaceIsNeverCancelled(t *testing.T) {
	stopped := [][3]float64{}
	for range 6 {
		stopped = append(stopped, [3]float64{-62, 130, 0})
	}
	_, runways, results := minutesApart(t, [2]float64{-20, 140}, stopped, [2]float64{-11, 110})
	for _, result := range results {
		assert.Nil(t, result.Transmission)
	}
	assert.True(t, held25(runways))
}

// Told to hold short, never cleared, and seen on the other side or calling from there.
func TestAnAircraftThatCrossedUnclearedGoesBackToGround(t *testing.T) {
	for _, calls := range []bool{false, true} {
		h, runways, said := crossing25(t, besideRunway25(185, 130), besideRunway25(120, 130))
		require.Contains(t, said, "hold short")
		h.World(beside25At(185, -200, 0))
		var sent atcruntime.Result
		if calls {
			var err error
			sent, err = h.Press(t.Context(), "request_crossing")
			require.NoError(t, err)
		} else {
			sent = reportAfter(t, h, time.Minute)
		}
		require.NotNil(t, sent.Transmission)
		assert.Contains(t, sent.Transmission.Text, "contact Ground")
		assert.False(t, held25(runways))
		assert.Nil(t, towerState(t, h).Crossing)
	}
}

// Moving up in the line past the end of the runway is not leaving it.
func TestAHeldCrossingMovingUpInTheLineStillWaits(t *testing.T) {
	h, _, said := crossing25(t, besideRunway25(32, 133), besideRunway25(-20, 100))
	require.Contains(t, said, "hold short")
	h.World(beside25At(-20, 182, 0))
	cleared := reportAfter(t, h, time.Minute)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cross runway two five")
}

// A crossing still waiting for its channel when it is taken back is not said after the
// runway has gone to somebody else. The soonest that can be is when it is refused the
// second time it is looked at.
func TestACrossingIsNeverSaidAfterItsRunwayHasGoneBack(t *testing.T) {
	own, ahead := besideRunway25(185, 130), besideRunway25(120, 130)
	h, runways := ottawa(t, judging("crossing_request", 0.95, map[string]string{"runway": "25"}))
	_, err := h.Coordination(t.Context(), lentToCross("25", "14"))
	require.NoError(t, err)
	crossing := checksIn(t, h.World(contract.WorldView{Ownship: own})).Transmission
	require.Contains(t, crossing.Text, "cross runway two five")
	h.World(stoppedAt(contract.WorldView{Ownship: own}, [2]float64{ahead.LatitudeDeg, ahead.LongitudeDeg}, "SKW3841"))
	require.Equal(t, crossingCancelled, reportAfter(t, h, 76*time.Second).Transmission.Text)

	kept, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	assert.True(t, crossing.StaleAt.Before(kept.Until))
}

func TestACrossingTooLateToSayIsGivenAgain(t *testing.T) {
	h, runways, _ := unheardAtTheLine(t)
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{
		TransmissionID: towerState(t, h).Crossing.Issued, Reason: contract.DeliveryStale,
	})
	require.NoError(t, err)
	again := reportAfter(t, h, time.Second)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "cross runway two five")
	assert.True(t, held25(runways))
}
