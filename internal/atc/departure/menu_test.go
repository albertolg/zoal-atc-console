package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A departure worked by button with no model: the check-in that identifies the
// aircraft, a climb to the level set in the cockpit, and its readback.
func TestADepartureIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h := ottawa(t, &contract.AbsentModel{})
	world := out(4, 45, 2500)
	selected := 5000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &selected}
	h.World(world)

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "check_in", menu.Items[0].Key)
	assert.Equal(t, "OTTAWA DEPARTURE, TEST123, passing 2500 feet for 5000 feet", menu.Items[0].Sentence)

	result, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "check-in answered: %s", result.NoActionReason)
	require.True(t, departureState(t, h).Identified, result.Transmission.Text)

	higher := 9000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &higher}
	h.World(world)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	climb, offered := menu.Offered("climb:9000")
	require.True(t, offered, "a climb to the level set in the cockpit: %v", menu.Items)
	assert.Equal(t, "OTTAWA DEPARTURE, TEST123, request 9000 feet", climb.Sentence)

	result, err = h.Press(ctx, "climb:9000")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.True(t, result.Transmission.RequiresReadback, result.Transmission.Text)
	h.Scene(ctx, "4-departure")
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	result, err = h.Press(ctx, key)
	require.NoError(t, err)
	assert.Equal(t, "departure_readback_correct", result.NoActionReason)
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	h := ottawa(t, &contract.AbsentModel{})
	world := out(4, 45, 2500)
	selected := 5000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &selected}
	h.World(world)
	_, err := h.Press(context.Background(), "check_in")
	require.NoError(t, err)
	higher := 9000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &higher}
	h.World(world)
	_, err = h.Press(context.Background(), "climb:9000")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(context.Background())
	require.True(t, owed)
	_, err = h.Press(context.Background(), key)
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}
