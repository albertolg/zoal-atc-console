package answer_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Only a fact the sheet holds now is offered, and "say again" only where there
// is something to repeat.
func TestTheQuestionsOfferedAreTheFactsTheSheetHolds(t *testing.T) {
	sheet := []answer.Fact{{Key: "altimeter", Detail: "29.92"}}
	askable := []answer.Askable{
		{Fact: "altimeter", Label: "Altimeter?", Ask: "say altimeter"},
		{Fact: "runway_in_use", Label: "Runway?", Ask: "say runway in use"},
	}

	items := answer.Questions(sheet, askable, false, "Toronto Ground", "AC21")
	assert.Equal(t, []contract.MenuItem{{
		Key: contract.AskKey("altimeter"), Label: "Altimeter?", Sentence: "Toronto Ground, AC21, say altimeter",
	}}, items)

	items = answer.Questions(sheet, askable, true, "Toronto Ground", "AC21")
	assert.Len(t, items, 2)
	assert.Equal(t, contract.SayAgainKey, items[0].Key)
	assert.Equal(t, "Toronto Ground, AC21, say again", items[0].Sentence)

	assert.Empty(t, answer.Questions(nil, askable, false, "Toronto Ground", "AC21"))
}
