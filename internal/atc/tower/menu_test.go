package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A takeoff by button, on a console with no model: ready for departure at the
// runway Ground sent the aircraft to, the clearance, and its readback.
func TestATakeoffIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h, _ := ottawa(t, &contract.AbsentModel{})
	h.World(at("holdshort25", true))
	_, err := h.Coordination(ctx, groundHandoff("25"))
	require.NoError(t, err)

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "ready_departure", menu.Items[0].Key)
	assert.Equal(t, "Tower, TEST123, ready for departure, runway 25", menu.Items[0].Sentence)

	result, err := h.Press(ctx, "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")

	h.Scene(ctx, "3-tower")
	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	result, err = h.Press(ctx, key)
	require.NoError(t, err)
	assert.Equal(t, "tower_readback_correct", result.NoActionReason)
	assert.True(t, towerState(t, h).Clearance.ReadBack)
}

// An aircraft Ground lent here to cross is offered the crossing, not the
// departure. Out of Halifax on 23 November ACA252 was handed to Tower holding
// short of 14 on its way to 23, and the bar offered "Ready for departure" and
// nothing that said cross. Across, and going back to Ground, it is offered no
// departure either.
func TestACrossingIsAskedForByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h, _ := ottawa(t, &contract.AbsentModel{})
	h.World(at("holdshort25", true))
	_, err := h.Coordination(ctx, lentToCross("14", "07"))
	require.NoError(t, err)

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	require.NotEmpty(t, menu.Items)
	assert.Equal(t, "request_crossing", menu.Items[0].Key)
	assert.Equal(t, "Cross 14", menu.Items[0].Label)
	assert.Equal(t, "Tower, TEST123, holding short runway 14, request crossing", menu.Items[0].Sentence)
	for _, item := range menu.Items {
		assert.NotEqual(t, "ready_departure", item.Key, "not here to depart")
	}

	result, err := h.Press(ctx, "request_crossing")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cross runway one four")

	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, owed := h.ReadbackKey(ctx)
	require.True(t, owed)
	_, err = h.Press(ctx, key)
	require.NoError(t, err)
	require.True(t, towerState(t, h).Crossing.ReadBack)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	for _, item := range menu.Items {
		assert.NotEqual(t, "ready_departure", item.Key, "across and going back to Ground")
		assert.NotEqual(t, "request_crossing", item.Key, "already cleared across")
	}
}

// A landing by button: inbound, cleared, read back, and going around offered
// while the clearance stands.
func TestALandingIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h, _ := ottawa(t, &contract.AbsentModel{})
	h.World(at("fivemile25", false))

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	_, offered := menu.Offered("inbound_landing:25")
	require.True(t, offered, "with no runway in use the pilot chooses one: %v", menu.Items)
	result, err := h.Press(ctx, "inbound_landing:25")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category, result.Transmission.Text)

	state := towerState(t, h)
	require.NotNil(t, state.Clearance, "Tower answered without clearing: %q", result.Transmission.Text)
	require.NoError(t, h.Played(ctx))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.True(t, menu.Items[0].Readback)
	_, going := menu.Offered("going_around")
	assert.True(t, going)
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	h, _ := ottawa(t, &contract.AbsentModel{})
	h.World(at("holdshort25", true))
	_, err := h.Coordination(context.Background(), groundHandoff("25"))
	require.NoError(t, err)
	_, err = h.Press(context.Background(), "ready_departure")
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}

// An arrival told to continue has made its call and is owed the clearance, so
// "inbound" is no longer the call expected of it. Into Toronto on 26 November
// an AI arrival pressed it fourteen times in three minutes and was told to
// continue each time (#1083). The button is still there to press.
func TestAContinuingArrivalIsExpectedToSayNothingMore(t *testing.T) {
	ctx := context.Background()
	h, _ := ottawa(t, &contract.AbsentModel{})
	behind := flying(at("fivemile25", false), "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25"))
	h.World(behind)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, menu.Items)
	require.Equal(t, "inbound_landing", menu.Items[0].Key)
	require.True(t, menu.Items[0].Expected, "the first call is expected")

	result, err := h.Press(ctx, "inbound_landing:25")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "continue")
	require.NotNil(t, towerState(t, h).Continuing)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, offered := menu.Offered("inbound_landing:25")
	require.True(t, offered, "a pilot can still call: %v", menu.Items)
	for _, item := range menu.Items {
		assert.False(t, item.Expected, "%s", item.Key)
	}
}

// A departure held short for traffic has made its call and is owed the
// takeoff: Tower works it from the hold as the runway clears. "Ready" is no
// longer the call expected of it. Out of Billy Bishop under load an AI
// departure was held, read the hold back, and pressed the expected "ready"
// again, 72 times in 35 minutes, and was held again each time (#1123). The
// button is still there for a pilot who wants to call again.
func TestAHeldDepartureIsExpectedToSayNothingMore(t *testing.T) {
	ctx := context.Background()
	h, _ := ottawa(t, readyThenReadsBack("25"))
	waiting := at("holdshort25", true)
	h.World(flying(waiting, "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25")))

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	item, offered := menu.Offered("ready_departure")
	require.True(t, offered, "%v", menu.Items)
	require.True(t, item.Expected, "ready is the call expected at the line")

	held, err := h.Pilot(ctx, "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.Equal(t, "TEST123, hold short of runway two five, traffic one mile final.", held.Transmission.Text)
	_, err = h.Pilot(ctx, "holding short runway two five, test one two three")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).HeldShort, "held, and owed the takeoff")

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, offered = menu.Offered("ready_departure")
	require.True(t, offered, "a pilot can still call: %v", menu.Items)
	for _, item := range menu.Items {
		assert.False(t, item.Expected, "%s", item.Key)
		assert.False(t, item.Readback, "the hold short was read back and is owed no more: %s", item.Key)
	}
}
