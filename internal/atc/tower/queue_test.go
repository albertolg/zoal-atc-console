package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// behindHold25 is sixty metres behind the 25 hold line, further from the
// runway on the same taxiway: second in the queue there.
var behindHold25 = [2]float64{45.327102, -75.647770}

// stoppedAt adds an aircraft standing still at a point.
func stoppedAt(view contract.WorldView, point [2]float64, callsign string) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "track-" + callsign, Class: contract.TrackParticipant, Callsign: callsign,
		LatitudeDeg: point[0], LongitudeDeg: point[1], OnGround: true, Motion: contract.MotionStopped,
	})
	return view
}

func ownshipAt(point [2]float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: point[0], LongitudeDeg: point[1], OnGround: true,
	}}
}

// Two departures at one hold line, a departure rolling: only the first lines
// up.
func TestTheSecondAtTheHoldLineHoldsShort(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := rollingOn(ownshipAt(behindHold25), "JZA123")
	h.World(stoppedAt(view, places["holdshort25"], "SWA2527"))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic departing.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	state := towerState(t, h)
	assert.Nil(t, state.Clearance, "no line up and wait behind the aircraft ahead at the line")
	require.NotNil(t, state.HeldShort, "held short, and worked once the one ahead has gone")
}

// The runway free and nothing given away, the second at the line is still not
// cleared for takeoff through the aircraft in front of it.
func TestTheSecondAtTheHoldLineIsNotClearedThroughTheFirst(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(stoppedAt(ownshipAt(behindHold25), places["holdshort25"], "SWA2527"))

	result, err := h.Pilot(context.Background(), "ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold short of runway two five")
	assert.NotContains(t, result.Transmission.Text, "cleared for takeoff")
}

// The first at the line is not held by the one queued behind it.
func TestTheFirstAtTheHoldLineLinesUpWithAnotherBehind(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := rollingOn(at("holdshort25", true), "JZA123")
	h.World(stoppedAt(view, behindHold25, "UAL1768"))

	result, err := h.Pilot(context.Background(), "ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
}

// Held short behind the first, the second is lined up once the first is on
// its roll, without calling again.
func TestTheSecondLinesUpWhenTheFirstRolls(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := rollingOn(ownshipAt(behindHold25), "JZA123")
	h.World(stoppedAt(view, places["holdshort25"], "SWA2527"))
	held, err := h.Pilot(context.Background(), "ready runway two five")
	require.NoError(t, err)
	require.Contains(t, held.Transmission.Text, "hold short")

	waiting, err := h.World(stoppedAt(view, places["holdshort25"], "SWA2527")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission)
	assert.Equal(t, "tower_held_departure_behind_another", waiting.NoActionReason)

	lined, err := h.World(rollingOn(ownshipAt(behindHold25), "SWA2527")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, lined.Transmission)
	assert.Contains(t, lined.Transmission.Text, "line up and wait")
}

// onTheParallel is an aircraft on a taxiway 110 metres beside runway 25, this
// far down it from the threshold, taxiing toward it.
func onTheParallel(along float64) contract.AircraftState { return besideRunway25(along, 110) }

// besideRunway25 is that aircraft at another distance from the runway.
func besideRunway25(along, side float64) contract.AircraftState {
	at := alongRunway25(along)
	heading := bearing("threshold25", "threshold07") * math.Pi / 180
	return contract.AircraftState{
		LatitudeDeg:  at[0] - math.Sin(heading)*side/111_195,
		LongitudeDeg: at[1] + math.Cos(heading)*side/(111_195*math.Cos(at[0]*math.Pi/180)),
		HeadingDeg:   math.Mod(bearing("threshold25", "threshold07")+180, 360), OnGround: true,
	}
}

// At O'Hare SKW553U called ready 1,600 metres from the end of 27L with AAL3186
// ahead of it on the same taxiway, and was cleared for takeoff. It could never
// get past, and nobody else was given the runway.
func TestADepartureStillTaxiingToTheEndIsNotCleared(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	seen := func(own, other float64) contract.WorldView {
		view, ahead := contract.WorldView{Ownship: onTheParallel(own)}, onTheParallel(other)
		return stoppedAt(view, [2]float64{ahead.LatitudeDeg, ahead.LongitudeDeg}, "AAL3186")
	}
	result, err := h.World(seen(1600, 1300)).Pilot(context.Background(), "ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic departing.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is still anybody's")

	report := func(view contract.WorldView) contract.Outcome {
		out, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return out.Outcome
	}
	assert.Equal(t, "tower_held_departure_not_at_the_end_yet", report(seen(900, 20)).NoActionReason)
	assert.Equal(t, "tower_held_departure_behind_another", report(seen(110, 20)).NoActionReason, "at the end, and second there")
	cleared := report(contract.WorldView{Ownship: onTheParallel(60)})
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff", "first, without calling again")
}

// The one ahead on the parallel is not held by those behind it.
func TestTheFirstOnTheParallelGoes(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	behind := onTheParallel(110)
	h.World(stoppedAt(contract.WorldView{Ownship: onTheParallel(20)}, [2]float64{behind.LatitudeDeg, behind.LongitudeDeg}, "SKW553U"))
	result, err := h.Pilot(context.Background(), "ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

// With nobody ahead yet, somebody can still join in front before the end, so it
// is cleared when it gets there.
func TestADepartureFarFromTheEndIsClearedWhenItGetsThere(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	result, err := h.World(contract.WorldView{Ownship: onTheParallel(1600)}).Pilot(context.Background(), "ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five.", result.Transmission.Text)

	cleared, err := h.World(contract.WorldView{Ownship: onTheParallel(200)}).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}

// At O'Hare ENY4212 stood at the line for 28R with SKW3841 66 metres farther back,
// still on the taxiway and 24 metres farther from the runway. SKW3841 was cleared for
// takeoff, ENY4212 was held for it, and nobody left 28R again. The distances are theirs.
func TestOneStillOnTheTaxiwayIsBehindTheOneTurnedInAtTheLine(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	first := besideRunway25(54, 106)
	view := contract.WorldView{Ownship: besideRunway25(120, 130)}
	h.World(stoppedAt(view, [2]float64{first.LatitudeDeg, first.LongitudeDeg}, "ENY4212"))

	result, err := h.Pilot(t.Context(), "ready runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic departing.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is still the first one's")
}

// crossing25 is an aircraft lent here to cross 25, and what it is told when it calls
// with others standing about it.
func crossing25(t *testing.T, own contract.AircraftState, others ...contract.AircraftState) (*scenario.Harness, *authority, string) {
	t.Helper()
	h, runways := ottawa(t, judging("crossing_request", 0.95, map[string]string{"runway": "25"}))
	_, err := h.Coordination(t.Context(), lentToCross("25", "14"))
	require.NoError(t, err)
	view := contract.WorldView{Ownship: own}
	for _, other := range others {
		view = stoppedAt(view, [2]float64{other.LatitudeDeg, other.LongitudeDeg}, "SKW3841")
	}
	result := checksIn(t, h.World(view))
	require.NotNil(t, result.Transmission)
	return h, runways, result.Transmission.Text
}

// At O'Hare FFT1596 was third in the line beside 28R, 66 metres behind SKW3841, and was
// cleared across. The distances are theirs, and ENY4212's at the line.
func TestACrossingBehindAnotherInTheLineWaitsItsTurn(t *testing.T) {
	own := besideRunway25(185, 130)
	h, runways, said := crossing25(t, own, besideRunway25(120, 130), besideRunway25(54, 106))
	assert.Equal(t, "TEST123, hold short of runway two five.", said)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is not taken for one that cannot reach it")

	waiting, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission)

	first, err := h.World(contract.WorldView{Ownship: own}).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission, "first in the line now, without calling again")
	assert.Contains(t, first.Transmission.Text, "cross runway two five")
}

// At O'Hare SKW5674 stood at the line to cross 27C and UAL529 70 metres behind it, round
// the corner. UAL529 was cleared across, and SKW5674 was held short for it.
func TestTheFirstAtTheLineCrossesAndTheOneRoundTheCornerWaits(t *testing.T) {
	first, second := besideRunway25(500, 99), besideRunway25(486, 168)
	first.HeadingDeg = math.Mod(first.HeadingDeg+90, 360)
	second.HeadingDeg = math.Mod(second.HeadingDeg+196, 360)

	_, runways, said := crossing25(t, second, first)
	assert.Equal(t, "TEST123, hold short of runway two five.", said)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)

	_, _, said = crossing25(t, first, second)
	assert.Contains(t, said, "cross runway two five")
}

// One farther along the taxiway beside the runway is past the crossing, not in the
// line for it.
func TestAnAircraftFarAheadOnTheParallelDoesNotHoldACrossing(t *testing.T) {
	_, _, said := crossing25(t, besideRunway25(900, 110), besideRunway25(500, 110))
	assert.Contains(t, said, "cross runway two five")
}
