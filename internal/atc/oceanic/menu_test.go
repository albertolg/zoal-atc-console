package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A position report by button with no model, naming the next filed point
// ahead of the aircraft rather than one behind it.
func TestAPositionReportIsMadeByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	plan := contract.FlightPlan{CruiseAltitudeFt: 37000, Fixes: []contract.Fix{
		{Ident: "PASSED", LatitudeDeg: 50, LongitudeDeg: -50},
		{Ident: "AHEAD", LatitudeDeg: 50, LongitudeDeg: -40},
	}}
	h, err := scenarioFor(oceanic.Dependencies{
		Model: &contract.AbsentModel{}, Airspace: areas(),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return plan, true, nil
		}),
	})
	require.NoError(t, err)
	world := overWater(-45, 35000)
	world.Ownship.HeadingDeg = 90
	h.World(world)

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "position_report", menu.Items[0].Key)
	assert.Equal(t, "Gander Oceanic, TEST123, position, flight level 350, next AHEAD", menu.Items[0].Sentence)

	result, err := h.Press(ctx, "position_report")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category, result.Transmission.Text)
	assert.Equal(t, uint64(1), oceanicState(t, h).Reports)
	h.Scene(ctx, "7-oceanic")
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	plan := contract.FlightPlan{Fixes: []contract.Fix{{Ident: "AHEAD", LatitudeDeg: 50, LongitudeDeg: -40}}}
	h, err := scenarioFor(oceanic.Dependencies{
		Model: &contract.AbsentModel{}, Airspace: areas(),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return plan, true, nil
		}),
	})
	require.NoError(t, err)
	world := overWater(-45, 35000)
	world.Ownship.HeadingDeg = 90
	h.World(world)
	_, err = h.Press(context.Background(), "position_report")
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}

// filedOceanic is Gander with a filed plan and an aircraft eastbound at three
// five zero, which is the setup a menu about the plan needs.
func filedOceanic(t *testing.T, plan contract.FlightPlan) *scenario.Harness {
	t.Helper()
	h, err := scenarioFor(oceanic.Dependencies{
		Model: &contract.AbsentModel{}, Airspace: areas(),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return plan, true, nil
		}),
	})
	require.NoError(t, err)
	world := overWater(-45, 35000)
	world.Ownship.HeadingDeg = 90
	h.World(world)
	return h
}

// callFor finds one call on the menu, a list's option included.
func callFor(t *testing.T, menu contract.Menu, key string) contract.MenuItem {
	t.Helper()
	for _, item := range menu.Items {
		if item.Key == key {
			return item
		}
		for _, option := range item.Options {
			if option.Key == key {
				return option
			}
		}
	}
	require.FailNow(t, "the menu offers no "+key)
	return contract.MenuItem{}
}

// The pilot picks the level from a list: the one filed first, and the level
// already flown is not offered back.
func TestTheFiledLevelIsTheFirstOneOffered(t *testing.T) {
	h := filedOceanic(t, contract.FlightPlan{CruiseAltitudeFt: 37000})
	_, err := h.Press(context.Background(), "position_report")
	require.NoError(t, err)

	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)

	levels := callFor(t, menu, "level")
	assert.Equal(t, "Altitude", levels.Label)
	require.NotEmpty(t, levels.Options)

	first := levels.Options[0]
	assert.Equal(t, "level:37000", first.Key)
	assert.Equal(t, "FL370", first.Label)
	assert.Equal(t, "Gander Oceanic, TEST123, request flight level 370", first.Sentence)

	for _, option := range levels.Options {
		assert.NotEqual(t, "level:35000", option.Key, "the level flown is not offered back")
	}
}

// A filed level within five hundred feet of the one flown is not worth offering:
// a pilot would not ask for a thousand feet' worth of nothing.
func TestAFiledLevelCloseToTheOneFlownIsNotOffered(t *testing.T) {
	h := filedOceanic(t, contract.FlightPlan{CruiseAltitudeFt: 35400})
	_, err := h.Press(context.Background(), "position_report")
	require.NoError(t, err)

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	levels := callFor(t, menu, "level")
	assert.Equal(t, "level:36000", levels.Options[0].Key)
}

// The first report entering the area is the call a pilot makes, so it is the
// one marked expected, and there are no levels to pick from yet.
func TestNoLevelIsOfferedBeforeTheFirstReport(t *testing.T) {
	h := filedOceanic(t, contract.FlightPlan{CruiseAltitudeFt: 37000})
	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)

	expected := "position_report"
	assert.True(t, callFor(t, menu, expected).Expected)
	for _, item := range menu.Items {
		assert.NotEqual(t, "level", item.Key, "there is no level to pick from yet")
	}
}

// The readback of a level this position gave is offered by button once the
// cockpit has played it. Before that there is nothing to read back.
func TestTheLevelOutstandingIsReadBackByButton(t *testing.T) {
	h := filedOceanic(t, contract.FlightPlan{CruiseAltitudeFt: 37000})
	ctx := context.Background()

	_, err := h.Press(ctx, "position_report")
	require.NoError(t, err)
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	option := callFor(t, menu, "level:37000")

	_, err = h.Press(ctx, option.Key)
	require.NoError(t, err)
	require.NotNil(t, oceanicState(t, h).Assigned)

	// The pilot has not heard the words yet, so there is nothing to read back.
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "", readbackKey(menu))

	require.NoError(t, h.Played(ctx))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	key := readbackKey(menu)
	require.NotEmpty(t, key)
	assert.Contains(t, callFor(t, menu, key).Sentence, "flight level three seven zero")

	result, err := h.Press(ctx, key)
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "oceanic_readback_correct", result.NoActionReason)
}

func readbackKey(menu contract.Menu) string {
	for _, item := range menu.Items {
		if item.Readback {
			return item.Key
		}
	}
	return ""
}

// Once the aircraft has been sent on, the channel it was sent to is what the
// cockpit offers as one press to tune.
func TestTheChannelThePilotWasSentToIsOffered(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	_, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)
	assert.Equal(t, shanwick, menu.NextFrequencyHz)
}
