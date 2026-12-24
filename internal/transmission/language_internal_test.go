package transmission

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// The cockpit says the words in the pilot's language and is told which one,
// so it reads them with that language's pronunciation.
func TestAReplyInAnotherLanguageSaysThoseWordsAndNamesTheLanguage(t *testing.T) {
	transmission := contract.Transmission{Text: "AC21, roger.", FrequencyHz: 121_900_000}
	contract.Speaking(&transmission, contract.LanguageFrench, "AC21, reçu.")

	reply := speech(transmission, 7, 31)
	assert.Equal(t, "AC21, reçu.", reply.Text)
	assert.Equal(t, "fr", reply.Language)

	english := speech(contract.Transmission{Text: "AC21, roger."}, 8, 1)
	assert.Equal(t, "AC21, roger.", english.Text)
	assert.Empty(t, english.Language, "a client that does not read the field speaks English")

	encoded, err := wire.Encode(reply)
	assert.NoError(t, err)
	assert.Contains(t, string(encoded), `"language":"fr"`)
}

// A French transmission is said by a French speaker: the station's own voice
// where it is one, and otherwise one of French's chosen by the station.
func TestAFrenchTransmissionIsSaidByAFrenchSpeaker(t *testing.T) {
	french := VoicesFor(AccentFrench)
	assert.Equal(t, french[1], voiceIn(french[1], contract.LanguageFrench, "LFPG_DEL"))
	chosen := voiceIn(3, contract.LanguageFrench, "CYOW_DEL")
	assert.Contains(t, french, chosen)
	assert.Equal(t, chosen, voiceIn(3, contract.LanguageFrench, "CYOW_DEL"), "a position keeps its voice")
	assert.Contains(t, VoicesFor(AccentSpanish), voiceIn(3, contract.LanguageSpanish, "CYOW_DEL"))
	assert.Contains(t, VoicesFor(AccentItalian), voiceIn(3, contract.LanguageItalian, "CYOW_DEL"))
	assert.Equal(t, 3, voiceIn(3, contract.LanguageEnglish, "CYOW_DEL"))
}
