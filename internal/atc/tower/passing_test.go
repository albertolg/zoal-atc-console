package tower_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const proceedPast28R = "TEST123, proceed past the runway two eight right hold line."

// passing28R is GJS4587 at the first line for 28R on Papa, with Ground saying that it
// only goes past the two of them, and Tower having sent it on.
func passing28R(t *testing.T) (*scenario.Harness, *authority, *contract.Transmission) {
	t.Helper()
	h, runways := onPapa(t)
	lent := lentToCross("28R", "SC15")
	payload, err := json.Marshal(map[string]any{
		"runway": "28R", "callsign": "TEST123", "purpose": "crossing", "destination": "SC15",
		"passing": map[string]float64{"latitudeDeg": 41.967417, "longitudeDeg": -87.887789},
	})
	require.NoError(t, err)
	lent.Payload = payload
	_, err = h.Coordination(t.Context(), lent)
	require.NoError(t, err)
	said := checksIn(t, h.World(contract.WorldView{Ownship: gjs4587AtPapa}))
	require.NotNil(t, said.Transmission)
	return h, runways, said.Transmission
}

// It was told to "cross runway two eight right", and never did.
func TestAnAircraftPassingAHoldLineIsNotToldToCross(t *testing.T) {
	h, runways, said := passing28R(t)
	assert.Equal(t, proceedPast28R, said.Text)
	require.Len(t, said.Elements, 1)
	assert.Equal(t, contract.ElementCrossRunway, said.Elements[0].Kind, "what a simulated pilot goes on for")
	assert.True(t, holds28R(runways), "nobody lands over it meanwhile")

	along := facingAt(41.967417, -87.887789, 89.9)
	along.GroundspeedKts = 15
	h.World(contract.WorldView{Ownship: along})
	assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission)
	assert.True(t, holds28R(runways), "at the last line, and not past it")

	past := facingAt(41.96742, -87.88700, 89.9)
	past.GroundspeedKts = 15
	h.World(contract.WorldView{Ownship: past})
	sent := reportAfter(t, h, 5*time.Second)
	assert.False(t, holds28R(runways))
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Ground")
	assert.Equal(t, contract.RoleGround, coordinated(t, sent.Coordination, "tower.handoff").To)
}

func TestAnAircraftThatDoesNotGoPastTheLineIsStopped(t *testing.T) {
	h, runways, said := passing28R(t)
	delivered(t, h, said.ID, true)
	require.Nil(t, reportAfter(t, h, 80*time.Second).Transmission)
	stopped := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, stopped.Transmission)
	assert.Equal(t, "TEST123, hold position, hold short of runway two eight right.", stopped.Transmission.Text)
	delivered(t, h, stopped.Transmission.ID, true)
	reportAfter(t, h, 5*time.Second)
	assert.False(t, holds28R(runways))
}
