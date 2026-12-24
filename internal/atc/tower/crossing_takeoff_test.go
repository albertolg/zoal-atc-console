package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T3. An aircraft this position is putting across a runway is never cleared to
// take off from it.
//
// From a replay of a real CYYZ flight:
//
//	TOWER  AC21, cross runway one five left.
//	PILOT  Hold short of runway 15L traffic on the runway AC21.
//	TOWER  AC21, runway one five left, wind ..., cleared for takeoff.
//
// The aircraft was departing 05. The judge read a runway and a hold short as a
// departure request, and nothing in the takeoff path asked whether that runway
// was the one the aircraft was only here to cross.

func TestARunwayBeingCrossedIsNeverATakeoffRunway(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	}}
	h, _ := ottawa(t, model)

	_, err := h.Coordination(context.Background(), lentToCross("14", "07"))
	require.NoError(t, err)
	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)
	require.Contains(t, crossed.Transmission.Text, "cross runway one four")

	said, err := h.Pilot(context.Background(), "hold short of runway one four, traffic on the runway")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.NotContains(t, said.Transmission.Text, "cleared for takeoff")
	assert.Contains(t, said.Transmission.Text, "cross runway one four",
		"the clearance they hold is the answer")

	state := towerState(t, h)
	if state.Clearance != nil {
		assert.NotEqual(t, "takeoff", string(state.Clearance.Kind), "no takeoff clearance was recorded")
	}
}

// Before the crossing has gone out, a request that names that runway is the
// crossing request it is.
func TestARequestNamingTheCrossingRunwayGetsTheCrossing(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	}}
	h, _ := ottawa(t, model)

	_, err := h.Coordination(context.Background(), lentToCross("14", "07"))
	require.NoError(t, err)

	said, err := h.Pilot(context.Background(), "tower, holding short runway one four")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.NotContains(t, said.Transmission.Text, "cleared for takeoff")
	assert.Contains(t, said.Transmission.Text, "cross runway one four")
}
