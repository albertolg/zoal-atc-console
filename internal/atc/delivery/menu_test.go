package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// noModel is a console started with no language model: every call fails, and
// a test that reaches one has a press that was not understood on its own.
func noModel(t *testing.T) contract.LanguageModel {
	return contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		t.Helper()
		t.Errorf("a pressed call reached the language model")
		return contract.ModelResponse{}, contract.ErrModelAbsent
	})
}

func pressing(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ", CruiseAltitudeFt: 23000}),
	})
}

// keys is the procedural calls a menu offers, without its questions.
func keys(menu contract.Menu) []string {
	var out []string
	for _, item := range menu.Items {
		if !strings.HasPrefix(item.Key, contract.AskPrefix) && item.Key != contract.SayAgainKey {
			out = append(out, item.Key)
		}
	}
	return out
}

// A whole clearance by button, with no model behind the console: the request,
// the clearance, the readback and the handoff to Ground.
func TestAClearanceIsFlownByButtonWithNoModel(t *testing.T) {
	ctx := context.Background()
	h := pressing(t, noModel(t))

	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	assert.Equal(t, []string{"clearance_ifr", "vfr_departure", "radio_check"}, keys(menu))
	item, _ := menu.Offered("clearance_ifr")
	assert.Equal(t, "Ottawa Clearance, TEST123, request IFR clearance to Charlie Yankee Yankee Zulu", item.Sentence)

	result, err := h.Press(ctx, "clearance_ifr")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared to Toronto Lester B Pearson Intl airport")
	assert.True(t, result.Transmission.RequiresReadback)

	// Not before the pilot has heard it. Out of Ottawa the cockpit's
	// auto-readback read clearances back the moment the button appeared,
	// twenty seconds before they played.
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, owed := h.ReadbackKey(ctx)
	assert.False(t, owed, "no readback is offered for a clearance that has not played")

	require.NoError(t, h.Played(ctx))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, menu.Items)
	h.Scene(ctx, "1-delivery")
	first := menu.Items[0]
	assert.True(t, first.Readback, "an outstanding clearance puts the readback first")
	assert.Contains(t, first.Sentence, "cleared to Toronto Lester B Pearson Intl airport")
	assert.Regexp(t, `, TEST123$`, first.Sentence, "the pilot identifies themselves at the end")

	result, err = h.Press(ctx, first.Key)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "Ground")
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.True(t, state.Clearance.ReadBack)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, groundChannel, menu.NextFrequencyHz, "the next frequency is the one the pilot was sent to")
	assert.Equal(t, []string{"radio_check"}, keys(menu))
}

// A readback button left over from a clearance since amended reads back
// nothing: the pilot is asked again rather than confirmed on the old one.
func TestAStaleReadbackIsNotAReadback(t *testing.T) {
	ctx := context.Background()
	// A key it no longer offers is judged by its words, and this console has
	// no model to judge them with.
	h := pressing(t, &contract.AbsentModel{})
	_, err := h.Press(ctx, "clearance_ifr")
	require.NoError(t, err)

	result, err := h.PressStale(ctx, "readback:000000000000", "cleared to somewhere else, TEST123")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.False(t, deliveryState(t, h).Clearance.ReadBack)
}

// Speaking still works beside the buttons: a spoken request, then a pressed
// readback, on a console with a model.
func TestSpeakingAndPressingMix(t *testing.T) {
	ctx := context.Background()
	h := pressing(t, judging("clearance_request", 0.95, nil))
	result, err := h.Pilot(ctx, "delivery, test one two three, IFR to Toronto")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.True(t, result.Transmission.RequiresReadback)

	require.NoError(t, h.Played(ctx), "the pilot hears it before reading it back")
	key, ok := h.ReadbackKey(ctx)
	require.True(t, ok)
	_, err = h.Press(ctx, key)
	require.NoError(t, err)
	assert.True(t, deliveryState(t, h).Clearance.ReadBack)
}

func TestQuestionsByButtonAreAnsweredAtOnce(t *testing.T) {
	h := pressing(t, &contract.AbsentModel{})
	_, err := h.Press(context.Background(), "clearance_ifr")
	require.NoError(t, err)
	scenario.AskEveryQuestion(t, h)
}

// "Say again" by button repeats what this position last said.
func TestSayAgainByButtonRepeatsTheLastTransmission(t *testing.T) {
	ctx := context.Background()
	said := "TEST123, cleared to Toronto Lester B Pearson Intl airport as filed."
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ"}),
		Exchanges: contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
			return []contract.Exchange{{Pilot: "request clearance", Controller: said, By: contract.RoleDelivery}}, nil
		}),
	})
	result, err := h.Press(ctx, contract.SayAgainKey)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, said, result.Transmission.Text)
}

// The departures off the runway in use are the pilot's to pick, and so is
// none: each is a call of its own under one "Departure" choice.
func TestADepartureIsPickedByButton(t *testing.T) {
	ctx := context.Background()
	fields, inUse := departingUnder(t, "USA United States", "01L", []contract.Procedure{sfo5(), sstik5(), sahey4()})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: &contract.AbsentModel{}, Airports: fields, Stations: stations(),
		Plans: filed(tahoe("SSTIK5 KAYEX")), Field: inUse,
	})
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	var departure contract.MenuItem
	for _, item := range menu.Items {
		if item.Key == "departure" {
			departure = item
		}
	}
	var labels []string
	for _, option := range departure.Options {
		labels = append(labels, option.Label)
	}
	assert.Equal(t, []string{"SFO5", "SSTIK5", "No SID"}, labels, "the departures off 01L, and none")

	result, err := h.Press(ctx, "sid:SFO5")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category, result.Transmission.Text)
	require.NotNil(t, deliveryState(t, h).Departure)
	assert.Equal(t, "SFO5", deliveryState(t, h).Departure.Ident)

	_, err = h.Press(ctx, "sid:NONE")
	require.NoError(t, err)
	assert.True(t, deliveryState(t, h).Departure.None, "no SID is a choice too")
}
