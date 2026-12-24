package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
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
// up. At Los Angeles SWA2527 and UAL1768, nose to tail at the 06R line, were
// both told "line up and wait" a second apart, and UAL1768 lined up on the
// runway behind SWA2527.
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
