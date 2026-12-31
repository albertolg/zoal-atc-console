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

// The en route phase is flown by button with no model: the check-in that
// identifies the aircraft, a request for the level set in the cockpit, and its
// readback.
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

// The levels offered are the ones Center would give, which eastbound are odd,
// with the one set in the cockpit first.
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

// A pilot going around weather asks by button, picking the side, because only
// the pilot sees the cells (FAA JO 7110.65 2-6-4). Told to advise when on
// course, they say so by button too, and the button goes once they have.
func TestAWeatherDeviationIsAskedForAndEndedByButton(t *testing.T) {
	ctx := context.Background()
	h := working(t, &contract.AbsentModel{})

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	_, offered := menu.Offered("deviation:left")
	require.False(t, offered, "not before the aircraft is identified")

	_, err = h.Press(ctx, "check_in")
	require.NoError(t, err)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	left, offered := menu.Offered("deviation:left")
	require.True(t, offered, "%v", menu.Items)
	assert.Equal(t, "MONTREAL, TEST123, request deviation left of course for weather", left.Sentence)
	either, offered := menu.Offered("deviation:either")
	require.True(t, offered)
	assert.Equal(t, "MONTREAL, TEST123, request deviations left and right of course for weather", either.Sentence)
	_, offered = menu.Offered("on_course")
	require.False(t, offered, "nothing to come back from yet")

	result, err := h.Press(ctx, "deviation:left")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, deviation left of course approved, advise when able to proceed on course.", result.Transmission.Text)
	require.True(t, centerState(t, h).Deviating)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	back, offered := menu.Offered("on_course")
	require.True(t, offered, "%v", menu.Items)
	assert.Equal(t, "MONTREAL, TEST123, back on course", back.Sentence)
	result, err = h.Press(ctx, "on_course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.False(t, centerState(t, h).Deviating)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, offered = menu.Offered("on_course")
	assert.False(t, offered)
}

// A deviation off a descend-via arrival cancels it, and the way back is a
// request to rejoin: by button that is one press, answered with the arrival
// and its altitudes (FAA JO 7110.65 4-5-7).
func TestAnArrivalLeftForWeatherIsRejoinedByButton(t *testing.T) {
	ctx := context.Background()
	h := descendingViaAsking(t)

	result, err := h.Press(ctx, "deviation:either")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "deviations left and right of course approved")
	require.True(t, centerState(t, h).ViaCancelled)

	h.World(eastOfBooth(30, 440))
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	_, offered := menu.Offered("on_course")
	assert.False(t, offered, "back on course would leave the arrival's altitudes cancelled")
	rejoin, offered := menu.Offered("rejoin_arrival")
	require.True(t, offered, "%v", menu.Items)
	assert.Equal(t, "VANCOUVER, TEST123, clear of weather, request to rejoin the arrival", rejoin.Sentence)

	result, err = h.Press(ctx, "rejoin_arrival")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "rejoin STAR, descend via the CANUC seven arrival")
	state := centerState(t, h)
	assert.True(t, state.DescendVia)
	assert.False(t, state.ViaCancelled)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, offered = menu.Offered("rejoin_arrival")
	assert.False(t, offered)
}
