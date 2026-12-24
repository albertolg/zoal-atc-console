//go:build model

package approach_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Approach's real-model suite is outside the hermetic gate, like the other roles'.
// Running it is an explicit request to test the configured model, so an
// unavailable provider is a failure rather than a skip.
const approachAcceptanceRepeats = 3

// approachCorpusVersion identifies the exact words below for a recorded run.
const approachCorpusVersion = "approach-corpus-v3"

type approachUtterance struct {
	llmtest.Utterance
	// Identified puts the tested turn after the conversation it needs.
	Identified bool
	// Slots is what the model must return in the slots, an empty value being a
	// slot it must leave out.
	Slots map[string]string
}

var approachCorpus = []*approachUtterance{
	// One act each: what Approach heard before "also" existed, kept so the longer
	// prompt is seen not to cost them.
	{Name: "check in", Says: "Ottawa approach, test one two three, one five miles northeast, descending eight thousand, landing runway two five", Want: "check_in"},
	{Name: "radio check", Says: "Ottawa approach, test one two three, how do you read", Want: "radio_check"},
	{Name: "field in sight", Identified: true, Says: "test one two three, we have the field in sight", Want: "field_in_sight"},
	{Name: "request the ILS", Identified: true, Says: "test one two three, request the ILS runway two five", Want: "approach_request"},
	{Name: "request lower", Identified: true, Says: "test one two three, request lower", Want: "descent_request"},
	{Name: "going around", Identified: true, Says: "test one two three, going around", Want: "missed_approach"},
	{Name: "mayday alone", Identified: true, Says: "mayday mayday mayday, test one two three, engine failure", Want: "distress"},

	{Name: "check in and field in sight", Says: "Ottawa approach, test one two three, one five miles northeast at eight thousand, field in sight",
		Want: "field_in_sight", Also: []string{"check_in"}},
	{Name: "field and the visual", Identified: true, Says: "test one two three, field in sight, request the visual runway two five",
		Want: "field_in_sight", Also: []string{"approach_request"}},
	{Name: "lower and pan pan", Identified: true, Says: "test one two three, request lower, and pan pan, we have a sick passenger",
		Want: "urgency", Also: []string{"descent_request"}},
	{Name: "readback then going around", Identified: true, Says: "cleared visual approach runway two five, test one two three, uh, going around",
		Want: "missed_approach", Also: []string{"readback"}},

	// The approach by its letter (A89), and not a letter where none was said.
	{Name: "the Zulu", Identified: true, Says: "test one two three, RNAV Zulu approach runway 23, please",
		Want: "approach_request", Slots: map[string]string{"approach": "rnav", "letter": "z", "runway": "23"}},
	{Name: "the Yankee", Identified: true, Says: "test one two three, can we get the R-NAV Yankee for runway two three",
		Want: "approach_request", Slots: map[string]string{"approach": "rnav", "letter": "y"}},
	{Name: "ILS Zulu misheard", Identified: true, Says: "test one two three request ILS zoo loo runway 5",
		Want: "approach_request", Slots: map[string]string{"approach": "ils", "letter": "z"}},
	{Name: "no letter", Identified: true, Says: "test one two three, request the RNAV runway two five",
		Want: "approach_request", Slots: map[string]string{"approach": "rnav", "letter": "", "not_authorised": ""}},
	{Name: "callsign letters", Identified: true, Says: "november three four zulu, request the ILS runway two five",
		Want: "approach_request", Slots: map[string]string{"approach": "ils", "letter": ""}},
	{Name: "direct to the fix", Identified: true, Says: "test one two three, request direct Deans for the ILS runway two five",
		Want: "approach_request", Slots: map[string]string{"approach": "ils", "runway": "25", "direct": "deans"}},
	{Name: "direct, no fix named", Identified: true, Says: "test one two three, can we go direct the initial fix for the RNAV runway two five",
		Want: "approach_request", Slots: map[string]string{"approach": "rnav", "direct": "yes"}},
	{Name: "vectors are not direct", Identified: true, Says: "test one two three, request vectors ILS runway two five",
		Want: "approach_request", Slots: map[string]string{"approach": "ils", "direct": ""}},
	{Name: "ATIS letter", Says: "Ottawa approach, test one two three, one five miles northeast, eight thousand, with information Zulu",
		Want: "check_in", Slots: map[string]string{"approach": "", "letter": ""}},
	{Name: "ATIS letter and an approach", Says: "Ottawa approach, test one two three, eight thousand, information Yankee, request the RNAV Zulu runway two five",
		Want: "check_in", Slots: map[string]string{"approach": "rnav", "letter": "z"}},
	{Name: "not RNP AR approved", Identified: true, Says: "test one two three, unable the RNP, we're not RNP AR approved",
		Want: "approach_request", Slots: map[string]string{"not_authorised": "yes"}},
	{Name: "unable authorisation required", Identified: true, Says: "unable RNAV Zulu, negative authorization required approval, test one two three",
		Want: "approach_request", Slots: map[string]string{"not_authorised": "yes"}},
}

func approachHeard(t *testing.T, judge *llmtest.Judge, said *approachUtterance) llmtest.Heard {
	t.Helper()
	ctx := context.Background()
	h := ottawa(t, judge)
	h.World(out(15, 45, 8000))
	if said.Identified {
		_, err := h.Pilot(ctx, "Ottawa approach, test one two three, one five miles northeast, descending eight thousand, landing runway two five")
		require.NoError(t, err)
		require.True(t, approachState(t, h).Identified,
			"%q needs an identified arrival before its tested turn; provider: %q", said.Name, judge.Judgement())
	}
	result, err := h.Pilot(ctx, said.Says)
	require.NoError(t, err)
	state := approachState(t, h)
	return llmtest.Heard{Intent: state.LastIntent, Also: state.AlsoHeard, Outcome: result.Outcome}
}

func TestConfiguredModelHearsApproachCorpus(t *testing.T) {
	corpus := llmtest.Corpus[*approachUtterance]{
		Version: approachCorpusVersion, Prompt: approach.JudgePromptVersion(), Passes: approachAcceptanceRepeats,
		TurnObserved: "approach.pilot_turn_observed", Utterances: approachCorpus, Hear: approachHeard,
		Check: approachSlots,
	}
	corpus.Run(t)
}

// approachSlots holds what the model returned in the slots to what the
// utterance names.
func approachSlots(t *testing.T, judge *llmtest.Judge, said *approachUtterance) {
	var read struct {
		Slots map[string]any `json:"slots"`
	}
	_ = json.Unmarshal([]byte(judge.Judgement()), &read)
	for slot, wanted := range said.Slots {
		got, _ := read.Slots[slot].(string)
		if !assert.Equal(t, wanted, strings.ToLower(got), "%q slot %s; provider: %q", said.Name, slot, judge.Judgement()) {
			return
		}
	}
}
