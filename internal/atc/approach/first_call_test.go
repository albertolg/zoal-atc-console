package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Into Vancouver the check-in was lost on the way in, and the next call —
// "descend niner thousand via one zero thousand", the pilot reporting the
// descent they had — was read as a request and answered "unable lower". A
// first call from an aircraft this position has never identified is the
// check-in, whatever the model made of it.
func TestAFirstCallReadAsADescentRequestIsTheCheckIn(t *testing.T) {
	h := ottawa(t, judging("descent_request", 0.98, map[string]string{"altitude_ft": "9000"}))
	h.World(out(10, 45, 9500))

	result, err := h.Pilot(context.Background(), "Ottawa approach, test one two three, descending niner thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.NotContains(t, result.Transmission.Text, "unable")
	assert.True(t, approachState(t, h).Identified)
}

// "Standby, AC21" acknowledges a stand-by. It was answered "say again".
func TestAnAcknowledgementIsNotAnswered(t *testing.T) {
	h := ottawa(t, judging("acknowledgement", 0.93, nil))
	h.World(out(10, 45, 6000))

	result, err := h.Pilot(context.Background(), "standby, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "a controller does not answer an acknowledgement")
	assert.Equal(t, "approach_acknowledgement", result.NoActionReason)
}

// "Which runway are we expecting?" is this position's question. It was
// answered "unable, Approach has no information on that", because the only
// runway Approach knew was one the pilot had asked for. The runway in use, and
// the approach this position would run them onto, is the answer.
func TestTheRunwayToExpectIsTheRunwayInUse(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"landing_runway"}}
	h := working(t, approach.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Weather: vfr(),
		Field: contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "07"}, strings.EqualFold(icao, "CYOW"), nil
		}),
	})
	h.World(out(20, 45, 8000))
	heard, err := h.Pilot(context.Background(), "which runway are we expecting")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, "TEST123, expect ILS runway zero seven.", answered.Text)
}

// The pilot's words are the last line of the prompt, in the "Pilot:" form the
// examples use. Buried in the facts alone they were read as a briefing: the
// model replied that the pilot transmission was missing.
func TestThePilotsWordsAreTheLastLineOfThePrompt(t *testing.T) {
	var prompt string
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if request.Task == contract.ModelTaskJudge {
			prompt = request.Prompt
		}
		return judging("acknowledgement", 0.93, nil).Invoke(ctx, request)
	})
	h := ottawa(t, model)
	h.World(out(10, 45, 6000))

	_, err := h.Pilot(context.Background(), "Standby AC21.")
	require.NoError(t, err)
	require.NotEmpty(t, prompt)
	assert.True(t, strings.HasSuffix(prompt, `Pilot: "Standby AC21."`), prompt[max(0, len(prompt)-200):])
}
