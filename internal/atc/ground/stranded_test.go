package ground_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// UAL318 stood at the end of its exit from 35L, on Mike, without a route, and one after
// another taxied up Mike through it (28 Dec). AAL1313 was told to hold 106 metres off, and
// had passed before it read that back.
func TestNobodyIsTaxiedThroughAnAircraftWaitingForItsRoute(t *testing.T) {
	for destination, inTime := range map[string]float64{"Gate B39": 250, "runway 34R": 150} {
		zones, inUse := newAuthority(), "34R"
		h := denverFor(t, "AAL1313", destination, &inUse, zones)
		require.NotNil(t, issuedTaxi(t, h, standing(39.83286, -104.66265, 0)))
		require.True(t, holds(t, zones, "AAL1313", "n575", "n574"), "both go past the exit")

		now, heldAt := scenarioNow, 0.0
		for latitude := 39.8440; latitude < 39.8488 && heldAt == 0; latitude += 0.00028 {
			now = now.Add(4 * time.Second)
			h.Advance(4 * time.Second)
			landed := stopped("UAL318", 39.84880, -104.66244, now)
			landed.Identification = contract.IdentificationReported
			view := standing(latitude, -104.66248, 0, landed)
			view.Ownship.GroundspeedKts = 15
			if said := tick(t, h, view).Transmission; said != nil {
				require.Contains(t, said.Text, "hold position")
				assert.True(t, said.Separates, "it does not wait behind routine calls")
				assert.True(t, said.StaleAt.IsZero(), "and is not dropped")
				heldAt = (39.84880 - latitude) * 111320
			}
		}
		assert.Greater(t, heldAt, inTime, destination)
		assert.False(t, holds(t, zones, "AAL1313", "n575", "n574"), "UAL318 may have the pavement it stands by")
	}
}

// Its route is no use to anybody else before it has heard it and gone.
func TestAnArrivalWithARouteIsInTheWayUntilItMoves(t *testing.T) {
	zones, inUse := newAuthority(), "34R"
	landed := denverFor(t, "UAL318", "Gate B41", &inUse, zones)
	require.NotNil(t, issuedTaxi(t, landed, standing(39.84880, -104.66244, 290)))
	require.True(t, holds(t, zones, "UAL318", "n575", "n574"), "it goes up Mike")
	h := denverFor(t, "AAL1313", "Gate B39", &inUse, zones)
	require.NotNil(t, issuedTaxi(t, h, standing(39.83286, -104.66265, 0)))

	seen := stopped("UAL318", 39.84880, -104.66244, scenarioNow)
	seen.Identification = contract.IdentificationReported
	coming := standing(39.8465, -104.66248, 0, seen)
	coming.Ownship.GroundspeedKts = 15
	held := tick(t, h, coming)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "hold position")

	mark := func() bool {
		all, err := zones.Held(t.Context(), "KDEN", "UAL318")
		require.NoError(t, err)
		return slices.ContainsFunc(all, func(zone contract.SurfaceZone) bool { return zone.Purpose == "standing" })
	}
	require.True(t, mark())
	rolling := standing(39.84890, -104.66244, 0)
	rolling.Ownship.GroundspeedKts = 8
	tick(t, landed, rolling)
	assert.False(t, mark(), "it has moved off")
}
