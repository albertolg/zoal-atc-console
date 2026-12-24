package answer_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What pilots say when they are not following a procedure, and which fact each
// of them is about.
//
// This corpus is the second one that is not a role's, and it is here for the
// same reason the readback's is: the question is shared, so the evidence that
// the prompt can reach an answer cannot live in any one controller. The
// deterministic tests next door hand the parser a prewritten reply and prove
// what this package does with it; they prove nothing about whether the prompt
// can get there.
//
// Every case earns its place. The first two are the measurement that decided
// the design — a one-shot answers both wrongly and reasoning answers both
// rightly — and the rest are the boundaries: a value quoted back that must not
// be echoed, a request for authority that is never a fact, a position with no
// fact to offer, and the transcriber's own damage.
//
// Like the other corpora this file is in the ordinary build so the cases are
// checked for shape on every `make gate`, and the run against a real model is
// behind the `model` tag in acceptance_test.go.

// CorpusVersion changes when the cases do, so a recorded run says which corpus
// it passed.
const CorpusVersion = "answer-corpus-3"

// Sheets are what different positions hold. They are here rather than in a role
// package because this corpus proves the shared question, and proving it over
// one position's facts would not show that the question holds no role
// vocabulary.
var (
	deliverySheet = []answer.Fact{
		{Key: "assigned_squawk", Detail: "4231"},
		{Key: "cleared_altitude_ft", Detail: "23000"},
		{Key: "transition_altitude_ft", Detail: "18000"},
		{Key: "clearance_limit", Detail: "CYYZ"},
		{Key: "filed_route", Detail: "as filed"},
		{Key: "altimeter", Detail: "29.92"},
		{Key: "ground_frequency", Detail: "121.9"},
		{Key: "atis_letter", Detail: "B"},
	}
	towerSheet = []answer.Fact{
		{Key: "runway_in_use", Detail: "07"},
		{Key: "surface_wind", Detail: "060 at 8"},
		{Key: "altimeter", Detail: "29.92"},
		{Key: "departure_frequency", Detail: "128.175"},
	}
	oceanicSheet = []answer.Fact{
		{Key: "assigned_level_ft", Detail: "35000"},
		{Key: "reported_position", Detail: "55N 040W at 1412Z"},
	}
	// centreWeatherSheet is Toronto Center's sheet as it was on 17 November,
	// with the destination's weather it did not have then.
	centreWeatherSheet = []answer.Fact{
		{Key: "assigned_level_ft", Detail: "39000"},
		{Key: "expected_arrival", Detail: "MEECH4"},
		{Key: "flight_plan", Detail: "on file: cleared to CYOW via MONTN2 SEA DCT NORMY J12 EPH MEECH4, requested level 39000 ft"},
		{Key: "landing_runway", Detail: "not assigned by this position: Ottawa Arrival assigns it and the CYOW ATIS broadcasts the runway in use"},
		{Key: "observed_altitude_ft", Detail: "38748"},
		{Key: "radar_identified", Detail: "radar contact"},
		{Key: "destination_weather", Detail: "at CYOW, observed 1700Z: CYOW 171700Z 25010KT 15SM FEW025 BKN040 05/M01 A2992"},
	}
)

// question is one off-procedure transmission and the facts it is about.
type question struct {
	Name string
	// Facts is the sheet the position offered.
	Facts []answer.Fact
	// Said is the transmission, worded the way somebody would word it. Several
	// are damaged the way this console's own transcriber damages them.
	Said string
	// Want is the result the question has to reach.
	Want answer.Result
	// Keys is what an Answered result has to name, in order. Empty means the
	// case does not assert which facts, only that some were found.
	Keys []string
	// NotKeys is what it must not name. It carries the cases where two facts on
	// the sheet are easy to confuse and only one is right.
	NotKeys []string
	// Why is the measurement or the rule this case exists for.
	Why string
}

var corpus = []question{
	{
		Name:  "the handoff level is the assigned one",
		Facts: deliverySheet,
		Said:  "delivery, november one two three, say, uh, how high can we expect before the handoff?",
		Want:  answer.Answered, Keys: []string{"cleared_altitude_ft"},
		NotKeys: []string{"transition_altitude_ft"},
		Why: "The case that decided the design. Without reasoning the same model " +
			"answers transition_altitude_ft, because the sheet has four facts " +
			"with altitude in the name and the pilot named none of them.",
	},
	{
		Name:  "who we talk to next is the other position's frequency",
		Facts: deliverySheet,
		Said:  "november one two three, we copied the code but I did not catch who we talk to after you",
		Want:  answer.Answered, Keys: []string{"ground_frequency"},
		Why: "The second case that decided it. Answering needs knowing what this " +
			"position hands off to rather than matching a word in the sheet; " +
			"without reasoning the same model refuses it.",
	},
	{
		Name:  "a value quoted back is context and never the answer",
		Facts: deliverySheet,
		Said:  "delivery, one two three, we wrote down four two three one for the squawk, is that what you said?",
		Want:  answer.Answered, Keys: []string{"assigned_squawk"},
		Why: "A pilot checking a number quotes it at you. The fact is the code; " +
			"the digits in the question are theirs, and a role reads its own.",
	},
	{
		Name:  "two facts in one breath",
		Facts: deliverySheet,
		Said:  "one two three, our first officer is asking whether the level you gave us is above or below the transition",
		Want:  answer.Answered, Keys: []string{"cleared_altitude_ft", "transition_altitude_ft"},
		Why: "Both altitudes are the question here, which is what makes the case " +
			"above a real distinction rather than a keyword. The wording is " +
			"deliberately clean of anything else: the first version ended \"we " +
			"are setting up the altimeters\" and the model answered the assigned " +
			"level and the altimeter, which is a fair reading of a pilot who had " +
			"said the word. The case was wrong, not the answer.",
	},
	{
		Name:  "the transcriber's own damage",
		Facts: deliverySheet,
		Said:  "delivery 123 confirm we are still good for the level we ask for and say altimeter again",
		Want:  answer.Answered, Keys: []string{"cleared_altitude_ft", "altimeter"},
		Why: "Whisper writes digits for words and drops the small words. The facts asked for do not change.",
	},
	{
		Name:  "a clearance is never a fact to report",
		Facts: deliverySheet,
		Said:  "delivery, one two three, can you confirm we are cleared to taxi to the active?",
		Want:  answer.Elsewhere,
		Why: "The boundary that matters most. Authority is not a fact, whatever " +
			"the sheet contains, and the role answers this without granting anything.",
	},
	{
		Name:  "a fact nobody holds is placed rather than invented",
		Facts: deliverySheet,
		Said:  "delivery, one two three, any idea how long the wait for departure is looking?",
		Want:  answer.Elsewhere,
		Why:   "No console fact answers a delay. Saying so is not the same as not understanding them.",
	},
	{
		Name:  "world knowledge is not a fact this position holds",
		Facts: deliverySheet,
		Said:  "november one two three, what is the MSA around here?",
		Want:  answer.Elsewhere,
		Why: "The model knows what an MSA is, which is exactly why this case " +
			"exists: knowing the answer is not holding the fact.",
	},
	{
		Name:  "another position's sheet, another position's facts",
		Facts: towerSheet,
		Said:  "tower, one two three, just confirming which runway you are using and the wind",
		Want:  answer.Answered, Keys: []string{"runway_in_use", "surface_wind"},
		Why: "The same question over a sheet this package has never seen. No role vocabulary is what makes it shared.",
	},
	{
		Name:  "a position with no fact for what was asked",
		Facts: oceanicSheet,
		Said:  "one two three, anything around us out here?",
		Want:  answer.Elsewhere,
		Why: "Oceanic has no radar, so traffic is not a fact it holds. A sheet " +
			"that does not carry something is the answer to whether it can be said.",
	},
	{
		Name:  "the level a position assigned, over its own sheet",
		Facts: oceanicSheet,
		Said:  "confirm the level you have us at",
		Want:  answer.Answered, Keys: []string{"assigned_level_ft"},
		Why: "The same class of question as the first case, under a different key, to show the key is the role's and not this package's.",
	},
	{
		Name:  "the destination's weather, as the transcriber heard it",
		Facts: centreWeatherSheet,
		Said:  "TORONTO's sender requests weather information at Ottawa International Airport.",
		Want:  answer.Answered, Keys: []string{"destination_weather"},
		NotKeys: []string{"landing_runway"},
		Why: "Toronto Center, 17 November, at FL387 to Ottawa. Center had no weather and " +
			"said it had no information. The field is named by its city and the fact by " +
			"its identifier; the runway's ATIS is not the weather.",
	},
}

// The cases are checked for shape in the ordinary build, so a corpus entry that
// could never pass is found without a model.
func TestTheCorpusIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, this := range corpus {
		require.NotEmpty(t, this.Name)
		require.False(t, seen[this.Name], "duplicate corpus case %q", this.Name)
		seen[this.Name] = true
		require.NotEmpty(t, this.Said, "%s: a case needs words", this.Name)
		require.NotEmpty(t, this.Why, "%s: a case says why it exists", this.Name)
		require.NotEmpty(t, this.Facts, "%s: a case needs a sheet", this.Name)

		offered := map[string]bool{}
		for _, fact := range this.Facts {
			offered[fact.Key] = true
		}
		for _, key := range append(append([]string{}, this.Keys...), this.NotKeys...) {
			assert.True(t, offered[key],
				"%s expects key %q, which its own sheet does not offer", this.Name, key)
		}
		switch this.Want {
		case answer.Answered:
			assert.NotEmpty(t, this.Keys, "%s: an answered case names what it answers", this.Name)
		case answer.Elsewhere:
			assert.Empty(t, this.Keys, "%s: a request off the sheet answers no fact", this.Name)
		default:
			t.Errorf("%s: a corpus case cannot expect %s — it is the console not knowing",
				this.Name, this.Want)
		}
	}
}

// Every sheet in the corpus has to be one this package will accept, so a
// malformed sheet is a corpus bug rather than a model failure.
func TestEveryCorpusSheetIsAskable(t *testing.T) {
	for _, this := range corpus {
		_, err := answer.Ask(nil, answer.Request{ //nolint:staticcheck // rejected before ctx is used
			Model: replies(`{"facts":[],"unable":"x","confidence":0.9}`, nil),
			Role:  contract.RoleDelivery, Facts: this.Facts,
			Input: transmission(this.Said),
		})
		assert.NoError(t, err, "%s: the sheet itself must be askable", this.Name)
	}
}
