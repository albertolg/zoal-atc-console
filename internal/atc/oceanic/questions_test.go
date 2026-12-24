package oceanic_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A question asked by button (docs/architecture/pilot-menu.md): the pilot names
// the fact, so it is answered at once from the sheet with no model and no stand
// -by. "Say again" repeats the last thing this position said, in the language
// they heard it in.

// remembered is a flight's conversation with the console, and the one thing
// Oceanic said on it.
type remembered string

func (s remembered) Recent(context.Context, string, int) ([]contract.Exchange, error) {
	if s == "" {
		return nil, nil
	}
	return []contract.Exchange{{
		Pilot: "gander, how do you read", By: contract.RoleOceanic,
		Controller: string(s), At: time.Now(),
	}}, nil
}

// sayAgainOceanic is Gander with a position report on the sheet and a radio
// check already said, which is what gives the menu something to ask and
// something to repeat.
func sayAgainOceanic(t *testing.T, exchanges contract.Exchanges, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h, err := scenarioFor(oceanic.Dependencies{Model: model, Airspace: areas(), Exchanges: exchanges})
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(),
		"gander, test one two three, position five one north five zero west, flight level three five zero")
	require.NoError(t, err)
	return h
}

// "Say again" is the last thing this position said, said again. It is not run
// through the model: the words are known, and a model asked to read a repeat of
// its own words invents what was said.
func TestSayAgainRepeatsWhatThisPositionLastSaid(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.95,
		Slots: map[string]string{"altitude_ft": "35000", "next_fix": "five two north four zero west"},
	}, {
		Intent: "radio_check", Confidence: 0.95,
	}}}
	h := sayAgainOceanic(t, remembered("TEST123, readability five."), model)
	ctx := context.Background()

	_, err := h.Pilot(ctx, "gander, how do you read")
	require.NoError(t, err)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "say_again", callFor(t, menu, "say_again").Key, "there is something to repeat")

	result, err := h.Press(ctx, "say_again")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readability five.", result.Transmission.Text)
}

// A pilot who heard it in another language hears the repeat in that one. The
// record keeps both, and Spoken is the one said again.
func TestSayAgainIsSaidInTheLanguageThePilotHeardIt(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "position_report", Confidence: 0.95,
		Slots: map[string]string{"altitude_ft": "35000"},
	}}}
	h := sayAgainOceanic(t, &heardIn{}, model)
	h.Speaking(contract.LanguageFrench)
	ctx := context.Background()

	result, err := h.Press(ctx, "say_again")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readability five.", result.Transmission.Text,
		"what is sent stays English")
	assert.Equal(t, "TEST123, lisibilité cinq.", result.Transmission.Spoken,
		"and what they hear is the language they heard it in")
}

// heardIn is a radio check said in English and heard in French, which is what
// the conversation record keeps: Controller stays English because a model reads
// it, and Spoken is what the pilot heard.
type heardIn struct{}

func (*heardIn) Recent(context.Context, string, int) ([]contract.Exchange, error) {
	return []contract.Exchange{{
		Pilot: "gander, comment me lisez-vous", By: contract.RoleOceanic,
		Controller: "TEST123, readability five.", Spoken: "TEST123, lisibilité cinq.",
		Language: contract.LanguageFrench, At: time.Now(),
	}}, nil
}

// A question about a fact the sheet no longer holds is not answered from
// memory of what the sheet held. The button is a stale one the cockpit still
// drew, and the call it stands for is answered as any other.
func TestAQuestionAboutAFactNoLongerHeldIsNotAnswered(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := sayAgainOceanic(t, nil, model)

	result, err := h.PressStale(context.Background(), "ask:assigned_level_ft",
		"Gander Oceanic, TEST123, confirm assigned level")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "flight level",
		"no level was assigned, and none is invented to answer with")
}
