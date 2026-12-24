package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A tower with no radar of its own asks the centre's Departure seat for a
// release, and gets it, addressed back to the tower that asked.
func TestATowersReleaseRequestIsAnsweredReleased(t *testing.T) {
	h := ottawa(t, judging("unknown", 0.9, nil))
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "tower.release_request", From: contract.RoleTower, To: contract.RoleDeparture,
		FromStation: "CYOW_TWR",
		Payload:     []byte(`{"requestId":"evt-1:release","runway":"25","callsign":"TEST123"}`),
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "a landline, not the radio")
	require.Len(t, result.Coordination, 1)
	answer := result.Coordination[0]
	assert.Equal(t, "departure.released", answer.Kind)
	assert.Equal(t, contract.RoleTower, answer.To)
	assert.Equal(t, "CYOW_TWR", answer.StationID)
	assert.JSONEq(t, `{"requestId":"evt-1:release","runway":"25"}`, string(answer.Payload))
}
