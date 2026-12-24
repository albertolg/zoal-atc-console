package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who chose French hears the clearance in French, and nothing else
// about it changes: the same code, level and channel, and the transmission's
// Text — what the readback check and every other check read — is the English
// it always was.
func TestAPilotWhoChoseFrenchHearsTheClearanceInFrench(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))
	h.Speaking(contract.LanguageFrench)

	result, err := h.Pilot(context.Background(),
		"delivery, test one two three, IFR to charlie yankee yankee zulu, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	code := state.Clearance.Squawk

	assert.Equal(t, "TEST123, cleared to Toronto Lester B Pearson Intl airport, "+
		"climb and maintain flight level two three zero, "+
		"departure frequency one two eight point one seven five, "+
		"squawk "+spokenDigits(code)+", altimeter two niner niner two.", result.Transmission.Text)
	assert.Equal(t, contract.LanguageFrench, result.Transmission.Language)
	assert.Equal(t, "TEST123, autorisé à destination de l'aéroport Toronto Lester B Pearson Intl, "+
		"montez et maintenez niveau deux trois zéro, "+
		"fréquence départ un deux huit décimal un sept cinq, "+
		"transpondeur "+contract.LanguageFrench.Digits(code)+", altimètre deux neuf neuf deux.",
		result.Transmission.Spoken)
	assert.Equal(t, result.Transmission.Spoken, result.Transmission.Said())
}

// A clearance asked for again is the clearance as it went out, in the
// pilot's language as well as in English.
func TestAClearanceRepeatedIsSaidAgainInTheLanguageItWentOutIn(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))
	h.Speaking(contract.LanguageSpanish)

	first, err := h.Pilot(context.Background(), "request IFR clearance to CYYZ flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.NotEmpty(t, first.Transmission.Spoken)
	assert.Contains(t, first.Transmission.Spoken, "autorizado a aeropuerto Toronto Lester B Pearson Intl")
	assert.Contains(t, first.Transmission.Spoken, "ascienda y mantenga nivel de vuelo dos tres cero")

	again, err := h.Pilot(context.Background(), "request IFR clearance to CYYZ flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, first.Transmission.Text, again.Transmission.Text)
	assert.Equal(t, first.Transmission.Spoken, again.Transmission.Spoken)
}

// English is what a pilot who chose nothing hears, with no second rendering.
func TestAPilotWhoChoseNothingHearsOnlyEnglish(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))
	result, err := h.Pilot(context.Background(), "request IFR clearance to CYYZ flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Empty(t, result.Transmission.Spoken)
	assert.Empty(t, result.Transmission.Language)
}

// The readback button says a Spanish clearance back in Spanish.
func TestTheReadbackButtonSaysTheClearanceBackInThePilotsLanguage(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))
	h.Speaking(contract.LanguageSpanish)
	_, err := h.Pilot(context.Background(), "request IFR clearance to CYYZ flight level two three zero")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()))
	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)
	found := false
	for _, item := range menu.Items {
		if item.Readback {
			found = true
			t.Logf("sentence=%q said=%q", item.Sentence, item.Said)
			assert.Contains(t, item.Said, "autorizado a aeropuerto Toronto")
		}
	}
	assert.True(t, found)
}
