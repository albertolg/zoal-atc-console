package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Kennedy every encounter predicted inside two minutes was said as a
// safety alert, "advise you descend and maintain one five thousand
// immediately", for traffic four miles away and 3,100 feet below (A62). A
// loss a minute and a half away is planned around: the descent stops short of
// the traffic, said as an instruction with the traffic it is for, and the rest
// is owed.
func TestALossAMinuteAndAHalfAwayStopsTheDescent(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
	}}
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)

	// Descending through seven thousand toward three, a B738 level at four
	// thousand coming head on ten and a half miles away: through its level
	// about eighty seconds from now.
	descending := relativeTo(-10, 4, 250, 7000)
	stopped, err := h.World(trafficAt(descending, 250, 10.5, 4000, 70)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, stopped.Transmission, stopped.NoActionReason)
	assert.Equal(t, "TEST123, traffic, twelve o'clock, one zero miles, four thousand, B738, "+
		"descend and maintain five thousand, expect lower.", stopped.Transmission.Text)
	state := approachState(t, h)
	assert.Equal(t, 5000, state.Assigned.AltitudeFt)
	assert.Equal(t, 3000, state.WantedFt, "the rest is owed")
}

// Level with nothing short of the traffic to give, a loss a minute and a half
// away is traffic, called once, not an alert.
func TestALevelAircraftHasDistantTrafficCalledNotAlerted(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
	}}
	h := vectoring(t, model, relativeTo(-10, 4, 250, 3000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	level := relativeTo(-10, 4, 250, 3000)
	// Head on at 460 knots of closure, three miles is lost about seventy
	// seconds from now.
	called, err := h.World(trafficAt(level, 250, 12, 3200, 70)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, called.Transmission, called.NoActionReason)
	assert.Contains(t, called.Transmission.Text, "traffic, twelve o'clock, one two miles, three thousand two hundred, B738")
	assert.NotContains(t, called.Transmission.Text, "traffic alert")

	again, err := h.World(trafficAt(level, 250, 11.5, 3200, 70)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "B738", "called once")
	}
}
