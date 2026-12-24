package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// An aircraft this position never recorded as radar contact still leaves its
// airspace, and used to leave it talking to nobody.
//
// From the cockpit. AC21 checked in with Toronto Centre, was never identified,
// and the refusal ate everything an enroute controller does: 897 world changes
// committed `center_has_not_identified_this_aircraft` while the aeroplane sat
// inside that airspace on that frequency, plainly being worked — this position
// had already issued it flight level three three zero and taken the readback.
//
// What went with them, in the order the pilot should have had them: the arrival
// procedure, due a hundred miles out; the handoff to the terminal facility; and
// the handoff to Montreal Centre at the boundary.
//
// The last is the trap. Once across, the station resolves to the position that
// owns the sky, and that position cannot address a pilot still tuned to the one
// behind them — so 308 more outcomes committed
// `aircraft_not_addressable_on_center_frequency`, three requests for lower went
// unanswered, and the pilot found Montreal themselves.

// unidentified is an aircraft this position is working and never called radar
// contact: a level assigned and read back, and no identification.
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

// The one that must never wait. An aeroplane at the edge of the airspace is
// leaving whatever this position has written down about it.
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

// And the next controller is told, which is what makes it a handoff rather than
// an aircraft arriving unannounced.
func TestTheNextCentreIsToldAboutAnUnidentifiedAircraftToo(t *testing.T) {
	h := unidentified(t)

	h.World(flying(-81, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.RoleCenter, result.Coordination[0].To)
}

// The traffic call is the one identification is actually about: pointing at a
// return and telling somebody where it is. That still waits.
func TestTrafficIsStillNotCalledToAnUnidentifiedAircraft(t *testing.T) {
	h := unidentified(t)

	// Inside this airspace, with something worth calling alongside.
	h.World(alongside(flying(-74, 23000, 90), "traffic-1", 90, 5, 23500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_has_not_identified_this_aircraft", result.NoActionReason)
	assert.Zero(t, centerState(t, h).TrafficCalled)
}

// An identified aircraft is unaffected: the traffic call it was always going to
// get still happens.
func TestAnIdentifiedAircraftIsStillToldAboutTraffic(t *testing.T) {
	h := identified(t)

	h.World(alongside(flying(-74, 23000, 90), "traffic-1", 90, 5, 24500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "traffic")
	assert.Equal(t, uint8(1), centerState(t, h).TrafficCalled)
}

// A pilot who is not listening is still not somebody to transmit at, whatever
// this position has decided. That gate is the outer one and is unchanged.
func TestAnAircraftOnAnotherFrequencyIsStillNotAddressed(t *testing.T) {
	h := unidentified(t)
	h.Tune(centreChannel + 25000)

	h.World(flying(-81, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_addressable_on_center_frequency", result.NoActionReason)
}
