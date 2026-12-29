package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// UAL318 landed on 35L at Denver and stood on Mike for 16 minutes without a taxi route
// (28 Dec). Ground had taken the pavement to its gate while choosing the gate, refused
// the route for a crossing that wanted some of it, and kept the pavement.
func TestAnAircraftWithoutARouteHoldsNoPavement(t *testing.T) {
	zones, inUse := newAuthority(), "34R"
	for _, segment := range [][2]string{{"n574", "n575"}, {"n565", "n575"}} {
		zone := contract.Segment("KDEN", "CROSSING", segment[0], segment[1])
		zone.Place, zone.Purpose = "wanted for a crossing "+zone.Place, "wanted"
		zone.Until = scenarioNow.Add(time.Hour)
		reservation, err := zones.Reserve(t.Context(), []contract.SurfaceZone{zone})
		require.NoError(t, err)
		require.True(t, reservation.Granted)
	}
	h := denverFor(t, "UAL318", "gate", &inUse, zones)
	holdsNothing := func(when string) {
		held, err := zones.Held(t.Context(), "KDEN", "UAL318")
		require.NoError(t, err)
		assert.Empty(t, held, when)
	}
	landed := standing(39.84880, -104.66244, 205)
	answered, err := h.World(landed).Pilot(t.Context(), "Ground, request taxi to the gate")
	require.NoError(t, err)
	require.NotNil(t, answered.Transmission)
	require.Contains(t, answered.Transmission.Text, "hold position")
	holdsNothing("when it is told to hold")
	h.Advance(4 * time.Second)
	assert.Equal(t, "ground_still_held_for_traffic", tick(t, h, landed).NoActionReason)
	holdsNothing("when it is planned again")
}
