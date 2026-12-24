package tower

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseJudgementRanksActsByTowersPriority(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"frequency_change_request","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"runway_vacated","confidence":0.92,"slots":{"position":"bravo"}}]}`)
	require.NoError(t, err)
	assert.Equal(t, intentRunwayVacated, heard.primary().Intent)
	primary := heard.primary()
	assert.Equal(t, "bravo", primary.Slot("position"))
	assert.Equal(t, []string{"frequency_change_request"}, heard.Also())
	assert.False(t, heard.Doubted)
}

func TestParseJudgementDropsAnUnsureActBehindTheFirst(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"departure_request","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"radio_check","confidence":0.3}]}`)
	require.NoError(t, err)
	assert.Equal(t, intentDepartureRequest, heard.primary().Intent)
	assert.Empty(t, heard.Also())
}

func TestParseJudgementDoubtsAnUnsureActWithNothingConfidentBehindIt(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"departure_request","confidence":0.3,"slots":{"runway":"25"}}`)
	require.NoError(t, err)
	assert.Equal(t, intentUnknown, heard.primary().Intent)
	assert.Empty(t, heard.primary().Slots, "a half-heard runway goes with the reading")
	assert.True(t, heard.Doubted)
}

func TestParseJudgementRefusesMoreThanThreeActs(t *testing.T) {
	_, err := parseJudgement(`{"intent":"contact","confidence":0.9,"slots":{},"also":[` +
		`{"intent":"radio_check","confidence":0.9},{"intent":"readback","confidence":0.9},` +
		`{"intent":"runway_vacated","confidence":0.9}]}`)
	assert.Error(t, err)
}

func TestParseJudgementRefusesAnActNotOnTowersList(t *testing.T) {
	_, err := parseJudgement(`{"intent":"contact","confidence":0.9,"slots":{},"also":[{"intent":"taxi_request","confidence":0.9}]}`)
	assert.Error(t, err)
}

// A broken tail behind a good first act keeps the first act, unless what was
// broken might have been the go-around.
func TestParseJudgementSalvagesABrokenTailOnlyWhenItIsNoGoAround(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"runway_vacated","confidence":0.92,"slots":{},"also":[{"intent":"frequency_change_request","slots:{}}]}`)
	require.NoError(t, err)
	assert.Equal(t, intentRunwayVacated, heard.primary().Intent)

	_, err = parseJudgement(`{"intent":"readback","confidence":0.92,"slots":{},"also":[{"intent":"going_around","slots:{}}]}`)
	assert.Error(t, err, "a go-around that might have been lost is a say again, not a readback")
}

// What an emergency asked for is the emergency's, whichever act the model filed
// it under, and what it only read back is not (C101).
func TestParseJudgementGivesAnEmergencyWhatTheRestOfTheCallAskedFor(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"distress","confidence":0.98,"slots":{"problem":"engine fire"},` +
		`"also":[{"intent":"inbound_report","confidence":0.93,"slots":{"runway":"25"}}]}`)
	require.NoError(t, err)
	primary := heard.primary()
	assert.Equal(t, "25", primary.Slot("runway"))

	heard, err = parseJudgement(`{"intent":"distress","confidence":0.98,` +
		`"also":[{"intent":"readback","confidence":0.93,"slots":{"runway":"25"}}]}`)
	require.NoError(t, err)
	withoutIt := heard.primary()
	assert.Empty(t, withoutIt.Slot("runway"))
}
