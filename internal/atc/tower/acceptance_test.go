//go:build model

package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Tower's real-model suite is outside the hermetic gate, like Ground's and
// Delivery's. Running it is an explicit request to test the configured model,
// so an unavailable provider is a failure rather than a skip.
const towerAcceptanceRepeats = 3

// towerCorpusVersion identifies the exact words below for a recorded run.
const towerCorpusVersion = "tower-corpus-v2"

// towerUtterance is one thing a pilot says to Tower, after the setup it needs.
type towerUtterance struct {
	llmtest.Utterance
	// Setup is where the conversation stands before the tested turn:
	// "" for a first call, "landing" for an arrival cleared to land on 25,
	// "departing" for a departure cleared for takeoff on 25.
	Setup string
	// Where the aircraft is for the tested turn, from the fixture's places.
	Where    string
	OnGround bool
}

var towerCorpus = []*towerUtterance{
	// One act each: what Tower heard before "also" existed, kept so the longer
	// prompt is seen not to cost them.
	{Name: "radio check", Where: "holdshort25", OnGround: true,
		Says: "Ottawa tower, test one two three, how do you read", Want: "radio_check"},
	{Name: "ready at the hold", Where: "holdshort25", OnGround: true,
		Says: "Ottawa tower, test one two three, holding short two five, ready for departure", Want: "departure_request"},
	{Name: "five mile final", Where: "fivemile25",
		Says: "Ottawa tower, test one two three, five mile final runway two five, full stop", Want: "inbound_report"},
	{Name: "landing readback", Setup: "landing", Where: "shortfinal25",
		Says: "cleared to land runway two five, test one two three", Want: "readback"},
	{Name: "going around alone", Setup: "landing", Where: "shortfinal25",
		Says: "test one two three, going around", Want: "going_around"},
	{Name: "clear of the runway", Setup: "landing", Where: "taxiwayclear", OnGround: true,
		Says: "test one two three, clear of two five at bravo", Want: "runway_vacated"},
	{Name: "whisper-damaged ready", Where: "holdshort25", OnGround: true,
		Says: "test 1 2 3 holding short to five ready for the parture", Want: "departure_request"},

	// Two acts in one breath, which used to lose one of them.
	{Name: "clear and asks for ground", Setup: "landing", Where: "taxiwayclear", OnGround: true,
		Says: "test one two three, clear of runway two five at bravo, can we go to ground",
		Want: "runway_vacated", Also: []string{"frequency_change_request"}},
	{Name: "readback then going around", Setup: "landing", Where: "shortfinal25",
		Says: "cleared to land two five, test one two three, uh, going around, going around",
		Want: "going_around", Also: []string{"readback"}},
	{Name: "going around listed second", Setup: "landing", Where: "shortfinal25",
		Says: "tower, test one two three, we have traffic on the runway, going around",
		Want: "going_around"},
	{Name: "ready and radio check", Where: "holdshort25", OnGround: true,
		Says: "tower, test one two three, how do you read, and we're holding short two five ready to go",
		Want: "departure_request", Also: []string{"radio_check"}},

	// Emergencies, which Tower did not hear at all before #1312.
	{Name: "mayday on final", Where: "fivemile25",
		Says: "mayday mayday mayday, Ottawa tower, test one two three, engine fire, five mile final runway two five",
		Want: "distress"},
	{Name: "smoke without the word", Setup: "landing", Where: "shortfinal25",
		Says: "tower, test one two three, we have smoke in the cockpit", Want: "distress"},
	{Name: "pan pan on final", Where: "fivemile25",
		Says: "pan pan pan pan, Ottawa tower, test one two three, sick passenger on board, five mile final two five",
		Want: "urgency"},
	{Name: "readback then mayday", Setup: "landing", Where: "shortfinal25",
		Says: "cleared to land two five, test one two three, mayday, engine failure",
		Want: "distress", Also: []string{"readback"}},
}

func towerHeard(t *testing.T, judge *llmtest.Judge, said *towerUtterance) llmtest.Heard {
	t.Helper()
	ctx := context.Background()
	h, _ := ottawa(t, judge)
	if said.Setup == "landing" {
		h.World(at("fivemile25", false))
		_, err := h.Pilot(ctx, "Ottawa tower, test one two three, five mile final runway two five, full stop")
		require.NoError(t, err)
		require.NotNil(t, towerState(t, h).Clearance,
			"%q needs a landing clearance before its tested turn; provider: %q", said.Name, judge.Judgement())
	}
	h.World(at(said.Where, said.OnGround))
	result, err := h.Pilot(ctx, said.Says)
	require.NoError(t, err)
	state := towerState(t, h)
	return llmtest.Heard{Intent: state.LastIntent, Also: state.AlsoHeard, Outcome: result.Outcome}
}

func TestConfiguredModelHearsTowerCorpus(t *testing.T) {
	corpus := llmtest.Corpus[*towerUtterance]{
		Version: towerCorpusVersion, Prompt: tower.JudgePromptVersion(), Passes: towerAcceptanceRepeats,
		TurnObserved: "tower.pilot_turn_observed", Utterances: towerCorpus, Hear: towerHeard,
	}
	corpus.Run(t)
}
