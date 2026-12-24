package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func expectedKey(menu contract.Menu) string {
	for _, item := range menu.Items {
		if item.Expected {
			return item.Key
		}
	}
	return ""
}

// Into San Diego an AI arrival Tower sent around was offered only "inbound
// for landing", pressed it, and was told to continue on the approach it had
// just been sent off. "Going around" is the call a go-around asks for, and
// the missed approach and Approach's frequency follow it.
func TestAfterTowersGoAroundTheCallExpectedIsGoingAround(t *testing.T) {
	ctx := context.Background()
	h, _, _ := clearedToLand(t)
	sent, err := h.World(withTraffic(at("shortfinal25", false), "onrunway", "GABCD")).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "going_around", expectedKey(menu))

	result, err := h.Press(ctx, "going_around")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Approach")

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, "going_around", expectedKey(menu), "said once is enough")
	assert.NotEqual(t, "inbound_landing", expectedKey(menu), "the aircraft is Approach's now")
}

// Cleared to land, an arrival is offered "going around" for a pilot who
// decides to, and expected to say nothing: into Santa Ana an AI arrival was
// expected to go around a second after each landing clearance, pressed it,
// and went around twice.
func TestAClearedArrivalIsNotExpectedToGoAround(t *testing.T) {
	ctx := context.Background()
	h, _, _ := clearedToLand(t)
	h.World(at("shortfinal25", false))

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	offered := false
	for _, item := range menu.Items {
		offered = offered || item.Key == "going_around"
	}
	assert.True(t, offered, "the button stays for a pilot who goes around")
	assert.Empty(t, expectedKey(menu))
}
