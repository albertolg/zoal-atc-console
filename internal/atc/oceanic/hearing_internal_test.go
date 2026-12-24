package oceanic

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestParseJudgementRanksActsByOceanicsPriority(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"radio_check","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"position_report","confidence":0.92,"slots":{"altitude_ft":"5000"}}]}`)
	require.NoError(t, err)
	assert.Equal(t, intent("position_report"), heard.primary().Intent)
	primary := heard.primary()
	assert.Equal(t, "5000", primary.Slot("altitude_ft"))
	assert.Equal(t, []string{"radio_check"}, heard.Also())
	assert.False(t, heard.Doubted)
}

func TestParseJudgementPutsAMaydayFirstWhereverItWasListed(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"readback","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"distress","confidence":0.95,"slots":{"problem":"engine fire"}}]}`)
	require.NoError(t, err)
	assert.Equal(t, intentDistress, heard.primary().Intent)
	primary := heard.primary()
	assert.Equal(t, "engine fire", primary.Slot("problem"))
	assert.Equal(t, []string{"readback"}, heard.Also())
}

func TestParseJudgementDropsAnUnsureActBehindTheFirst(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"position_report","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"radio_check","confidence":0.3}]}`)
	require.NoError(t, err)
	assert.Equal(t, intent("position_report"), heard.primary().Intent)
	assert.Empty(t, heard.Also())
}

func TestParseJudgementDoubtsAnUnsureActWithNothingConfidentBehindIt(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"position_report","confidence":0.3,"slots":{"altitude_ft":"5000"}}`)
	require.NoError(t, err)
	assert.Equal(t, intentUnknown, heard.primary().Intent)
	assert.Empty(t, heard.primary().Slots, "a half-heard value goes with the reading")
	assert.True(t, heard.Doubted)
}

// A mumbled first act with a confident mayday behind it is the mayday, never
// a transmission in doubt.
func TestParseJudgementDoesNotDoubtAConfidentMaydayBehindAnUnsureAct(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"position_report","confidence":0.3,"slots":{},` +
		`"also":[{"intent":"distress","confidence":0.95}]}`)
	require.NoError(t, err)
	assert.Equal(t, intentDistress, heard.primary().Intent)
	assert.False(t, heard.Doubted)
}

func TestParseJudgementRefusesMoreThanThreeActs(t *testing.T) {
	_, err := parseJudgement(`{"intent":"radio_check","confidence":0.9,"slots":{},"also":[` +
		`{"intent":"readback","confidence":0.9},{"intent":"position_report","confidence":0.9},` +
		`{"intent":"unknown","confidence":0.9}]}`)
	assert.Error(t, err)
}

func TestParseJudgementRefusesAnActNotOnOceanicsList(t *testing.T) {
	_, err := parseJudgement(`{"intent":"radio_check","confidence":0.9,"slots":{},"also":[{"intent":"taxi_request","confidence":0.9}]}`)
	assert.Error(t, err)
}

// A broken tail behind a good first act keeps the first act, unless what was
// broken might have been an emergency.
func TestParseJudgementSalvagesABrokenTailOnlyWhenItIsNoEmergency(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"position_report","confidence":0.92,"slots":{},"also":[{"intent":"radio_check","slots:{}}]}`)
	require.NoError(t, err)
	assert.Equal(t, intent("position_report"), heard.primary().Intent)

	_, err = parseJudgement(`{"intent":"readback","confidence":0.92,"slots":{},"also":[{"intent":"distress","slots:{}}]}`)
	assert.Error(t, err, "a mayday that might have been lost is a say again, not a readback")
}

// What an emergency asked for is the emergency's, whichever act the model filed
// it under, and what it only read back is not (C101).
func TestParseJudgementGivesAnEmergencyWhatTheRestOfTheCallAskedFor(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"distress","confidence":0.98,"slots":{"problem":"engine fire"},` +
		`"also":[{"intent":"landing_request","confidence":0.93,"slots":{"airport":"CYQX"}}]}`)
	require.NoError(t, err)
	primary := heard.primary()
	assert.Equal(t, "CYQX", primary.Slot("airport"))

	heard, err = parseJudgement(`{"intent":"distress","confidence":0.98,` +
		`"also":[{"intent":"readback","confidence":0.93,"slots":{"airport":"CYQX"}}]}`)
	require.NoError(t, err)
	withoutIt := heard.primary()
	assert.Empty(t, withoutIt.Slot("airport"))
}

// A judgement with no JSON object in it is a failed reading, not a pilot with
// nothing to say. "Say again" is the answer; guessing at an intent is not.
func TestAJudgementWithNoObjectInItIsAFailedReading(t *testing.T) {
	for _, text := range []string{"", "I cannot classify that transmission.", "[1,2,3]"} {
		_, err := parseJudgement(text)
		require.Error(t, err, "and %q is not one", text)
	}
}

// The version is what a recorded run was flown with, so it is written down here
// rather than only in the prompt: a run that changes it is a run that must be
// flown again.
func TestTheJudgementPromptIsTheOneRecordedRunsWereFlownWith(t *testing.T) {
	assert.Equal(t, "oceanic-judge-v5", JudgePromptVersion())
	assert.Equal(t, judgePromptVersion, JudgePromptVersion())
}

// A console with no model configured cannot judge anything. Every turn is a
// "say again", and nothing is decided from a guess about what the pilot said.
func TestWithoutAModelNothingIsJudged(t *testing.T) {
	m := &Module{}
	heard, err := m.judge(context.Background(), State{SchemaVersion: stateSchema}, 1, contract.Input{
		Flight:     contract.FlightView{ID: "f", Callsign: "TEST123"},
		EventID:    "e1",
		Transcript: &contract.Transcript{Text: "request flight level three seven zero"},
	})
	require.Error(t, err)
	assert.Equal(t, intentUnknown, heard.primary().Intent)
}

// A readback with no model to compare it with is not a readback the console
// knows: it is an error, and the level stands.
func TestAReadbackNobodyCanJudgeIsAnError(t *testing.T) {
	m := &Module{}
	level := Level{ID: "t1", AltitudeFt: 37000, Text: "climb and maintain flight level three seven zero, TEST123"}
	_, err := m.readback(context.Background(), &recorder{}, State{SchemaVersion: stateSchema, Assigned: &level}, 1,
		contract.Input{
			Flight:  contract.FlightView{ID: "f", Callsign: "TEST123"},
			EventID: "e1",
			Transcript: &contract.Transcript{
				Text: "climb and maintain flight level three seven zero, TEST123", Confidence: 1,
			},
		})
	require.Error(t, err)
}

// The step Oceanic tells a pilot to take when a request is on nothing it holds.
// Only the two it can do are named; "nobody has it" is the answer, not a step.
func TestTheStepNamedIsOneOceanicCanActuallyTake(t *testing.T) {
	m := &Module{}
	assert.NotEmpty(t, m.instead(insteadReport).In(contract.LanguageEnglish))
	assert.NotEmpty(t, m.instead(insteadLevel).In(contract.LanguageEnglish))
	assert.Nil(t, m.instead(insteadNobody), "nothing to tell a pilot to do")
	assert.Nil(t, m.instead("something_else"))
}
