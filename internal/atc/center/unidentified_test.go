package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A position can be working an aircraft it never identified: one it has
// assigned a level but never told "radar contact". That aircraft is still owed
// its arrival and its handoffs. The handoff at the boundary matters most,
// because once across, the next position cannot address a pilot still tuned to
// this one.

// unidentified is an aircraft this position is working and never called radar
// contact: it has a level assigned and read back, and no identification.
func unidentified(t *testing.T) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: []judgementStub{
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "33000"}},
	}}
	h := working(t, model)

	result, err := h.Pilot(context.Background(), "montreal center, AC21 requests flight level three three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "this position is plainly working the aircraft")

	state := centerState(t, h)
	require.False(t, state.Identified, "and has never said radar contact")
	require.NotNil(t, state.Assigned, "but has given it a level")
	return h
}

// The handoff at the boundary never waits for identification.
func TestAnUnidentifiedAircraftLeavingTheAirspaceIsStillHandedOn(t *testing.T) {
	h := unidentified(t)

	h.World(flying(-81, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "handed on, not dropped")
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
	assert.Contains(t, result.Transmission.Text, "one three three point four")
	assert.Equal(t, string(contract.RoleCenter), centerState(t, h).HandedTo)
}

// The next controller is told about the aircraft too, so it does not arrive
// unannounced.
func TestTheNextCentreIsToldAboutAnUnidentifiedAircraftToo(t *testing.T) {
	h := unidentified(t)

	h.World(flying(-81, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.RoleCenter, result.Coordination[0].To)
}

// A traffic call points out a return relative to the aircraft's own, so it does
// wait for identification.
func TestTrafficIsStillNotCalledToAnUnidentifiedAircraft(t *testing.T) {
	h := unidentified(t)

	// The aircraft is inside this airspace, with traffic worth calling
	// alongside.
	h.World(alongside(flying(-74, 23000, 90), "traffic-1", 90, 5, 23500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_has_not_identified_this_aircraft", result.NoActionReason)
	assert.Zero(t, centerState(t, h).TrafficCalled)
}

// An identified aircraft still gets its traffic call.
func TestAnIdentifiedAircraftIsStillToldAboutTraffic(t *testing.T) {
	h := identified(t)

	h.World(alongside(flying(-74, 23000, 90), "traffic-1", 90, 5, 24500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "traffic")
	assert.Equal(t, uint8(1), centerState(t, h).TrafficCalled)
}

// A pilot on another frequency is not transmitted to, whatever this position
// has decided.
func TestAnAircraftOnAnotherFrequencyIsStillNotAddressed(t *testing.T) {
	h := unidentified(t)
	h.Tune(centreChannel + 25000)

	h.World(flying(-81, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_addressable_on_center_frequency", result.NoActionReason)
}
