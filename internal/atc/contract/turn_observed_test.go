package contract_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestATransmissionIsRecordedWithEverythingHeardInIt(t *testing.T) {
	heard := contract.Heard[string]{
		Act:    contract.Act[string]{Intent: "check_in", Confidence: 0.9},
		Others: []contract.Act[string]{{Intent: "radio_check"}},
	}
	body, err := json.Marshal(heard.Observed("unknown", nil))
	require.NoError(t, err)
	assert.JSONEq(t, `{"intent":"check_in","also":["radio_check"]}`, string(body))

	nothing := contract.Heard[string]{}
	assert.Equal(t, contract.TurnObserved{Intent: "unknown"}, nothing.Observed("unknown", nil))
}

func TestAJudgementThatFailedReadNothing(t *testing.T) {
	heard := contract.Heard[string]{Act: contract.Act[string]{Intent: "check_in"}}
	body, err := json.Marshal(heard.Observed("unknown", errors.New("no model")))
	require.NoError(t, err)
	assert.JSONEq(t, `{"intent":"unknown","judgementIssue":"no model"}`, string(body))
}

func TestACallOfferedIsRecordedWithTheActAPressOfItIs(t *testing.T) {
	var menu contract.Menu
	acts := map[string]contract.Act[string]{}
	offer := contract.Offering(&menu, acts)

	contract.Offer(&menu, acts, contract.MenuItem{Key: "readback", Label: "Read back", Sentence: "wilco", Readback: true}, "readback", nil)
	offer("ready", "Ready", "Tower, AC21, ready", "departure_request", contract.Slots{"runway": "23"})

	assert.Equal(t, []contract.MenuItem{
		{Key: "readback", Label: "Read back", Sentence: "wilco", Readback: true},
		{Key: "ready", Label: "Ready", Sentence: "Tower, AC21, ready"},
	}, menu.Items)
	assert.Equal(t, map[string]contract.Act[string]{
		"readback": {Intent: "readback", Confidence: 1, Slots: contract.Slots{}},
		"ready":    {Intent: "departure_request", Confidence: 1, Slots: contract.Slots{"runway": "23"}},
	}, acts)
}
