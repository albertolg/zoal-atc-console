package runtime

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot answered in Spanish who presses a button hears themselves say it in
// Spanish; the station and callsign are kept, and so is every value.
func TestAButtonIsSaidInThePilotsLanguage(t *testing.T) {
	es, fr := contract.LanguageSpanish, contract.LanguageFrench
	assert.Equal(t, "Ottawa Ground, AC21, solicito rodaje, pista 25",
		pilotSaid(es, "Ottawa Ground, AC21, request taxi, runway 25"))
	assert.Equal(t, "Ottawa Ground, AC21, demande roulage vers la piste 07",
		pilotSaid(fr, "Ottawa Ground, AC21, request taxi to runway 07"))
	assert.Equal(t, "Montreal Center, AC21, solicito ascenso a nivel de vuelo 350",
		pilotSaid(es, "Montreal Center, AC21, request climb to flight level 350"))
	assert.Equal(t, "Ottawa Departure, AC21, passant 3000 pieds pour 5000 pieds",
		pilotSaid(fr, "Ottawa Departure, AC21, passing 3000 feet for 5000 feet"))
	assert.Equal(t, "Ottawa Arrival, AC21, nivel de vuelo 120",
		pilotSaid(es, "Ottawa Arrival, AC21, flight level 120"))
	assert.Equal(t, "Ottawa Arrival, AC21, solicito aproximación ILS pista 25",
		pilotSaid(es, "Ottawa Arrival, AC21, request ILS approach runway 25"))
	assert.Equal(t, "Gander Oceanic, AC21, posición, nivel de vuelo 350, próximo DOGAL",
		pilotSaid(es, "Gander Oceanic, AC21, position, flight level 350, next DOGAL"))
	assert.Equal(t, "Ottawa Clearance, AC21, solicito la salida OTTAW5",
		pilotSaid(es, "Ottawa Clearance, AC21, request the OTTAW5 departure"))
	it := contract.LanguageItalian
	assert.Equal(t, "Milano Controllo, AC21, richiediamo discesa a livello di volo 240",
		pilotSaid(it, "Milano Controllo, AC21, request descent to flight level 240"))
	assert.Equal(t, "Linate Ground, AC21, richiediamo rullaggio per la pista 36",
		pilotSaid(it, "Linate Ground, AC21, request taxi to runway 36"))
}

// A clause the table does not have leaves the whole call in English, and
// English is never translated.
func TestAButtonWithNoTranslationIsSaidInEnglish(t *testing.T) {
	assert.Empty(t, pilotSaid(contract.LanguageSpanish, "Ottawa Ground, AC21, something nobody wrote down"))
	assert.Empty(t, pilotSaid(contract.LanguageEnglish, "Ottawa Ground, AC21, request taxi"))
}

// Every clause is written in every language the console speaks.
func TestEveryButtonClauseHasEveryLanguage(t *testing.T) {
	for _, clause := range pilotClauses {
		for _, language := range contract.Languages {
			if language.English() {
				continue
			}
			assert.NotEmpty(t, clause.said[language], "%s has no %s", clause.pattern, language)
		}
	}
}

// A runway's side is said as a word in every language, and nothing else that
// ends in the same letters is touched.
func TestAButtonSaysTheRunwaysSide(t *testing.T) {
	en, es, fr := contract.LanguageEnglish, contract.LanguageSpanish, contract.LanguageFrench
	for _, tc := range []struct {
		language      contract.Language
		written, said string
	}{
		{en, "Toronto Ground, AC21, request taxi to runway 15L", "Toronto Ground, AC21, request taxi to runway 15 left"},
		{en, "Toronto Tower, AC21, holding short runway 06R, request crossing", "Toronto Tower, AC21, holding short runway 06 right, request crossing"},
		{en, "Toronto Arrival, AC21, request ILS approach runway 16C", "Toronto Arrival, AC21, request ILS approach runway 16 center"},
		{en, "Toronto Ground, AC21, crossed runway 15L/33R", "Toronto Ground, AC21, crossed runway 15 left/33 right"},
		{en, "Ottawa Ground, AC21, request taxi, runway 25", "Ottawa Ground, AC21, request taxi, runway 25"},
		{en, "Ottawa Ground, SPEEDBIRD 15L, request taxi to the gate", "Ottawa Ground, SPEEDBIRD 15L, request taxi to the gate"},
		{en, "taxi to runway one five left, AC21", "taxi to runway one five left, AC21"},
		{es, "Toronto Ground, AC21, solicito rodaje, pista 15L", "Toronto Ground, AC21, solicito rodaje, pista 15 izquierda"},
		{fr, "Toronto Ground, AC21, demande roulage, piste 15R", "Toronto Ground, AC21, demande roulage, piste 15 droite"},
		{contract.LanguageItalian, "Malpensa Ground, AC21, richiediamo rullaggio per la pista 35R", "Malpensa Ground, AC21, richiediamo rullaggio per la pista 35 destra"},
	} {
		assert.Equal(t, tc.said, runwaysSaid(tc.language, tc.written))
	}
	for _, language := range contract.Languages {
		assert.Len(t, runwaySides[language], 3, "%s", language)
	}
}
