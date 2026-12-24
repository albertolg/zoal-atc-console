package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// An arrival worked by button with no model: the check-in that identifies it,
// the field in sight, the visual approach and its readback.
func TestAnArrivalIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(), Weather: vfr(),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "25", Reason: "wind"}, true, nil
		}),
	})
	h.World(out(15, 45, 8000))

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "check_in", menu.Items[0].Key)
	assert.Equal(t, "OTTAWA TERMINAL, TEST123, 8000 feet", menu.Items[0].Sentence)

	result, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.True(t, approachState(t, h).Identified, result.Transmission.Text)

	result, err = h.Press(ctx, "field_in_sight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.NotNil(t, approachState(t, h).Approach, result.Transmission.Text)

	h.Scene(ctx, "5-approach")
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	result, err = h.Press(ctx, key)
	require.NoError(t, err)
	assert.Equal(t, "approach_readback_correct", result.NoActionReason)
	assert.True(t, approachState(t, h).Approach.ReadBack)
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(), Weather: vfr(),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "25", Reason: "wind"}, true, nil
		}),
	})
	h.World(out(15, 45, 8000))
	_, err := h.Press(context.Background(), "check_in")
	require.NoError(t, err)
	_, err = h.Press(context.Background(), "field_in_sight")
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}

// The approaches the field publishes are the pilot's to pick, the runway in
// use's first, each asked for by name.
func TestAnApproachIsPickedByButton(t *testing.T) {
	ctx := context.Background()
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(), Weather: vfr(),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "07", Reason: "wind"}, true, nil
		}),
	})
	h.World(out(15, 45, 8000))
	_, err := h.Press(ctx, "check_in")
	require.NoError(t, err)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	var choice contract.MenuItem
	for _, item := range menu.Items {
		if item.Key == "approach" {
			choice = item
		}
	}
	require.NotEmpty(t, choice.Options, "the published approaches: %v", menu.Items)
	var labels []string
	for _, option := range choice.Options {
		labels = append(labels, option.Label)
	}
	assert.Contains(t, labels, "ILS 07")

	var ils contract.MenuItem
	for _, option := range choice.Options {
		if option.Label == "ILS 07" {
			ils = option
		}
	}
	result, err := h.Press(ctx, ils.Key)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category, result.Transmission.Text)
}

// The field is the call expected only once the arrival is near enough to see
// it: at forty-nine miles a pilot reporting it in sight would be cleared a
// visual approach from wherever they are (#1054). The field publishes no
// approach this console holds, so the visual is the approach.
func TestTheFieldIsExpectedInSightOnlyNearIt(t *testing.T) {
	ctx := context.Background()
	unpublished := contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		field, found, err := airports().Airport(ctx, icao)
		field.Procedures = nil
		return field, found, err
	})
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: unpublished, Stations: stations(), Weather: vfr(),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "25", Reason: "wind"}, true, nil
		}),
	})
	h.World(out(49, 90, 10000))
	_, err := h.Press(ctx, "check_in")
	require.NoError(t, err)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	if expected, ok := menu.Expected(); ok {
		assert.NotContains(t, expected.Key, "field_in_sight", "forty-nine miles out")
	}
	assert.True(t, offers(menu, "field_in_sight"), "still offered, for a pilot who has it")

	h.World(out(12, 90, 4000))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	expected, ok := menu.Expected()
	require.True(t, ok, "twelve miles out the field is expected")
	assert.Equal(t, "field_in_sight", expected.Key)
}

func offers(menu contract.Menu, key string) bool {
	for _, item := range menu.Items {
		if item.Key == key {
			return true
		}
	}
	return false
}
