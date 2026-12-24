package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure the pilot asked to take from an intersection is said with it, and
// the handoff tells Tower so the takeoff clearance names it too (T36).
func TestAnIntersectionAskedForTravelsWithTheHandoff(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07 at alpha"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "07"}},
	}})
	h.World(at("gate12"))
	taxi, err := h.Pilot(context.Background(), "request runway zero seven at alpha")
	require.NoError(t, err)
	require.NotNil(t, taxi.Transmission)
	assert.Contains(t, taxi.Transmission.Text, "taxi to runway zero seven at Alpha")
	require.NotNil(t, groundState(t, h).Taxi)
	assert.Equal(t, "A", groundState(t, h).Taxi.Intersection)

	h.World(at("hold07"))
	offered, err := h.Pilot(context.Background(), "holding short of runway zero seven, test one two three")
	require.NoError(t, err)
	require.Len(t, offered.Coordination, 1)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(offered.Coordination[0].Payload, &payload))
	assert.Equal(t, "A", payload["intersection"])
}

// A full-length departure carries none.
func TestAFullLengthHandoffCarriesNoIntersection(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "07"}},
	}})
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	h.World(at("hold07"))
	offered, err := h.Pilot(context.Background(), "holding short of runway zero seven, test one two three")
	require.NoError(t, err)
	require.Len(t, offered.Coordination, 1)
	assert.Equal(t, contract.RoleTower, offered.Coordination[0].To)
	assert.NotContains(t, string(offered.Coordination[0].Payload), "intersection")
}
