package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A seat's own intents, for these tests only: a mayday outranks a request,
// which outranks a readback, which outranks the unknown.
type said string

var ranks = map[said]int{"distress": 4, "request": 3, "readback": 2, "unknown": 1}

func seat() contract.ActRules[said] {
	return contract.ActRules[said]{
		Accepted: func(intent said) bool { return ranks[intent] > 0 },
		Priority: func(intent said) int { return ranks[intent] },
		Unknown:  "unknown", MinimumConfidence: 0.65, MaxActs: 3,
		Salvage: true, NeverDropped: []said{"distress"},
	}
}

func TestTheActTheSeatRanksHighestIsAnsweredFirst(t *testing.T) {
	heard, err := contract.ReadActs(`{"intent":"readback","confidence":0.9,"slots":{},`+
		`"also":[{"intent":"distress","confidence":0.95,"slots":{"problem":"engine fire"}}]}`, seat())
	require.NoError(t, err)
	assert.Equal(t, said("distress"), heard.Primary("unknown").Intent)
	assert.Equal(t, "engine fire", heard.Act.Slot("problem"))
	assert.Equal(t, []string{"readback"}, heard.Also())
	assert.False(t, heard.Doubted)
}

// An unsure first act is discarded; with nothing confident behind it the turn
// is in doubt, and with something confident behind it, it is not.
func TestAnUnsureFirstActIsDoubtedOnlyWhenNothingIsPromotedOverIt(t *testing.T) {
	heard, err := contract.ReadActs(`{"intent":"request","confidence":0.3,"slots":{"level":"5000"}}`, seat())
	require.NoError(t, err)
	assert.Equal(t, said("unknown"), heard.Act.Intent)
	assert.Empty(t, heard.Act.Slots, "its slots go with it")
	assert.True(t, heard.Doubted)
	assert.InDelta(t, 0.3, heard.Unsure, 1e-9)

	heard, err = contract.ReadActs(`{"intent":"request","confidence":0.3,"slots":{},`+
		`"also":[{"intent":"distress","confidence":0.95}]}`, seat())
	require.NoError(t, err)
	assert.Equal(t, said("distress"), heard.Act.Intent)
	assert.False(t, heard.Doubted, "a mumbled request with a confident mayday behind it is a mayday")
}

func TestABrokenTailIsCutOffUnlessItMightBeAMayday(t *testing.T) {
	heard, err := contract.ReadActs(`{"intent":"request","confidence":0.9,"slots":{},"also":[{"intent":"readback","slots:{}}]}`, seat())
	require.NoError(t, err)
	assert.Equal(t, said("request"), heard.Act.Intent)
	assert.Empty(t, heard.Others)

	_, err = contract.ReadActs(`{"intent":"request","confidence":0.9,"slots":{},"also":[{"intent":"distress","slots:{}}]}`, seat())
	assert.Error(t, err)

	strict := seat()
	strict.Salvage = false
	_, err = contract.ReadActs(`{"intent":"request","confidence":0.9,"slots":{},"also":[{"intent":"readback","slots:{}}]}`, strict)
	assert.Error(t, err, "a seat that does not salvage refuses it whole")
}

func TestAnActTheSeatCannotAnswerIsNotPutFirst(t *testing.T) {
	rules := seat()
	rules.Answerable = func(act contract.Act[said]) bool { return act.Slot("level") != "" }
	heard, err := contract.ReadActs(`{"intent":"readback","confidence":0.9,"slots":{},`+
		`"also":[{"intent":"request","confidence":0.9}]}`, rules)
	require.NoError(t, err)
	assert.Equal(t, said("readback"), heard.Act.Intent)
	assert.Equal(t, []string{"request"}, heard.Also())
}

func TestAJudgementOutsideTheSeatsTermsIsRefused(t *testing.T) {
	for name, object := range map[string]string{
		"an intent the seat does not have": `{"intent":"taxi","confidence":0.9,"slots":{}}`,
		"one behind the first":             `{"intent":"request","confidence":0.9,"slots":{},"also":[{"intent":"taxi","confidence":0.9}]}`,
		"a confidence above one":           `{"intent":"request","confidence":1.5,"slots":{}}`,
		"more acts than the seat reads": `{"intent":"request","confidence":0.9,"slots":{},"also":[` +
			`{"intent":"readback","confidence":0.9},{"intent":"readback","confidence":0.9},{"intent":"readback","confidence":0.9}]}`,
		"a field the schema does not have": `{"intent":"request","confidence":0.9,"slots":{},"clearance":"yes"}`,
		"a second object":                  `{"intent":"request","confidence":0.9,"slots":{}}{"intent":"request"}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := contract.ReadActs(object, seat())
			assert.Error(t, err)
		})
	}
}

// Acts behind the first are kept in the order the seat would work through
// them, and an unsure one is dropped rather than dragging the turn down.
func TestTheActsBehindAreRankedAndTheUnsureDropped(t *testing.T) {
	heard, err := contract.ReadActs(`{"intent":"distress","confidence":0.9,"slots":{},"also":[`+
		`{"intent":"readback","confidence":0.9},{"intent":"request","confidence":0.9}]}`, seat())
	require.NoError(t, err)
	assert.Equal(t, []string{"request", "readback"}, heard.Also())

	heard, err = contract.ReadActs(`{"intent":"distress","confidence":0.9,"slots":{},"also":[`+
		`{"intent":"readback","confidence":0.9},{"intent":"request","confidence":0.2}]}`, seat())
	require.NoError(t, err)
	assert.Equal(t, []string{"readback"}, heard.Also())
}
