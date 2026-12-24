package center_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// En route by button with no model: the check-in that identifies the aircraft,
// a request for the level set in the cockpit, and its readback.
func TestEnRouteIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h := working(t, &contract.AbsentModel{})

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "check_in", menu.Items[0].Key)
	assert.Equal(t, "MONTREAL, TEST123, flight level 230", menu.Items[0].Sentence)

	result, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.True(t, centerState(t, h).Identified, result.Transmission.Text)

	world := flying(-74, 23000, 90)
	wanted := 27000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &wanted}
	h.World(world)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	level, offered := menu.Offered("level:27000")
	require.True(t, offered, "%v", menu.Items)
	assert.Equal(t, "MONTREAL, TEST123, request climb to flight level 270", level.Sentence)

	result, err = h.Press(ctx, "level:27000")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.True(t, result.Transmission.RequiresReadback, result.Transmission.Text)
	h.Scene(ctx, "6-center")
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	result, err = h.Press(ctx, key)
	require.NoError(t, err)
	assert.Equal(t, "center_readback_correct", result.NoActionReason)
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	h := working(t, &contract.AbsentModel{})
	_, err := h.Press(context.Background(), "check_in")
	require.NoError(t, err)
	world := flying(-74, 23000, 90)
	wanted := 27000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &wanted}
	h.World(world)
	_, err = h.Press(context.Background(), "level:27000")
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}

// The levels offered are the ones Center would give: right for the direction
// of flight, eastbound odd, and the one set in the cockpit first.
func TestTheLevelsOfferedAreRightForTheDirectionOfFlight(t *testing.T) {
	ctx := context.Background()
	h := working(t, &contract.AbsentModel{})
	_, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	world := flying(-74, 23000, 90)
	wanted := 27000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &wanted}
	h.World(world)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	var level contract.MenuItem
	for _, item := range menu.Items {
		if item.Key == "level" {
			level = item
		}
	}
	require.NotEmpty(t, level.Options)
	assert.LessOrEqual(t, len(level.Options), contract.MaxOptions)
	assert.Equal(t, "level:27000", level.Options[0].Key, "the cockpit's level first")
	for _, option := range level.Options {
		var feet int
		_, err := fmt.Sscanf(option.Key, "level:%d", &feet)
		require.NoError(t, err)
		if feet > 18000 && feet <= 41000 {
			assert.Equal(t, 1, (feet/1000)%2, "%d is wrong for eastbound", feet)
		}
	}
}
