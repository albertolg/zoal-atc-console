package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handedAt is Ground giving Tower a departure that asked for an intersection.
func handedAt(runway, intersection string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{
		"runway": runway, "callsign": "TEST123", "intersection": intersection,
	})
	return contract.CoordinationEvent{
		Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
		Payload: payload,
	}
}

// When clearing an aircraft for takeoff from an intersection, state the runway
// intersection (FAA JO 7110.65 3-9-10): the pilot asked Ground for Kilo, and
// Tower clears them from where they are.
func TestAnIntersectionThePilotAskedForIsSaidInTheTakeoffClearance(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	_, err := h.Coordination(context.Background(), handedAt("25", "K"))
	require.NoError(t, err)

	cleared, err := h.World(at("holdshort25", true)).Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "runway two five at Kilo")
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}

// A full-length departure is the runway alone: nothing is said about an
// intersection the pilot never asked for.
func TestAFullLengthDepartureNamesNoIntersection(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	_, err := h.Coordination(context.Background(), groundHandoff("25"))
	require.NoError(t, err)

	cleared, err := h.World(at("holdshort25", true)).Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	assert.NotContains(t, cleared.Transmission.Text, "runway two five at")
	assert.NotContains(t, cleared.Transmission.Text, "intersection")
}

// The intersection belongs to the runway it was asked for: cleared off another
// runway, the aircraft is not told it is at Kilo.
func TestAnIntersectionOnAnotherRunwayIsNotSaid(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	_, err := h.Coordination(context.Background(), handedAt("07", "K"))
	require.NoError(t, err)

	cleared, err := h.World(at("holdshort25", true)).Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.NotContains(t, cleared.Transmission.Text, "Kilo")
}
