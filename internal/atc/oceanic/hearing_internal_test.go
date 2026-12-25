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

// An airport or runway requested in any act belongs to the emergency. One only
// read back does not.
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

// A judgement with no JSON object in it is a failed reading and is answered
// "say again".
func TestAJudgementWithNoObjectInItIsAFailedReading(t *testing.T) {
	for _, text := range []string{"", "I cannot classify that transmission.", "[1,2,3]"} {
		_, err := parseJudgement(text)
		require.Error(t, err, "and %q is not one", text)
	}
}

// A recorded run names the prompt version it was flown with, so changing the
// prompt has to change the version, and this test with it.
func TestTheJudgementPromptIsTheOneRecordedRunsWereFlownWith(t *testing.T) {
	assert.Equal(t, "oceanic-judge-v5", JudgePromptVersion())
	assert.Equal(t, judgePromptVersion, JudgePromptVersion())
}

// With no model configured nothing is judged, and every turn is a "say again".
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

// A readback with no model to compare it is an error, and the level stands.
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

// Only the two steps Oceanic can take are named. insteadNobody has no sentence.
func TestTheStepNamedIsOneOceanicCanActuallyTake(t *testing.T) {
	m := &Module{}
	assert.NotEmpty(t, m.instead(insteadReport).In(contract.LanguageEnglish))
	assert.NotEmpty(t, m.instead(insteadLevel).In(contract.LanguageEnglish))
	assert.Nil(t, m.instead(insteadNobody), "nothing to tell a pilot to do")
	assert.Nil(t, m.instead("something_else"))
}
