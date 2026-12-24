package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func announcement(language contract.Language) string {
	if language == contract.LanguageFrench {
		return "à toutes les stations."
	}
	return "attention all aircraft."
}

// An announcement goes in front of what was to be said, in both languages,
// and is a broadcast of its own where nothing was.
func TestAnAnnouncementGoesInFrontOrStandsAlone(t *testing.T) {
	input := contract.Input{EventID: "e1", Station: contract.StationView{ID: "TWR", FrequencyHz: 118_000_000},
		Flight: contract.FlightView{Language: contract.LanguageFrench}}

	alone := contract.Announcing(contract.Outcome{NoActionReason: "nothing"}, contract.RoleTower, input, announcement)
	if assert.NotNil(t, alone.Transmission) {
		assert.Equal(t, contract.CategoryBroadcast, alone.Transmission.Category)
		assert.Equal(t, "attention all aircraft.", alone.Transmission.Text)
		assert.Equal(t, "à toutes les stations.", alone.Transmission.Spoken)
		assert.Empty(t, alone.NoActionReason)
	}

	said := &contract.Transmission{ID: "e1:tx", Category: contract.CategoryClearance, Text: "AC21, cleared to land.",
		Spoken: "AC21, autorisé atterrissage.", Language: contract.LanguageFrench, RequiresReadback: true}
	before := contract.Announcing(contract.Outcome{Transmission: said}, contract.RoleTower, input, announcement)
	assert.Equal(t, "attention all aircraft. AC21, cleared to land.", before.Transmission.Text)
	assert.Equal(t, "à toutes les stations. AC21, autorisé atterrissage.", before.Transmission.Spoken)
	assert.Equal(t, contract.CategoryClearance, before.Transmission.Category)
	assert.Equal(t, "AC21, cleared to land.", said.Text, "the original is not changed under the caller")

	datalink := &contract.Transmission{ID: "e1:tx", Text: "AC21, climb.", Datalink: true}
	assert.Equal(t, "AC21, climb.", contract.Announcing(contract.Outcome{Transmission: datalink}, contract.RoleTower, input, announcement).Transmission.Text)
}
