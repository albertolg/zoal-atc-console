package transcription_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/transcription"
)

// The flight that showed the gap: AC21 from Toronto to Montreal, which the
// generic prompt heard as "C21", "Montreux Center" and "HA BBS7".
func montreal() transcription.Situation {
	return transcription.Situation{
		Callsign: "ACA21", Telephony: "AIR CANADA",
		Station:     "Montreal Centre",
		Stations:    []string{"Montreal Centre"},
		Frequencies: []string{"132.45"},
		Places:      []string{"Montreal", "Montreal / Pierre Elliott Trudeau Intl"},
		Runways:     []string{"06L", "24R"},
		Route:       []string{"DEDKI5 departure", "MIGLO", "HABBS7 arrival"},
	}
}

func TestAPromptKnowsTheFlight(t *testing.T) {
	prompt := transcription.Prompt(montreal())
	for _, want := range []string{
		"Air Canada 21", "ACA21", "Montreal Centre", "HABBS7 arrival",
		"runway 06L", "132.45", "squawk",
	} {
		assert.Contains(t, prompt, want)
	}
	assert.True(t, strings.HasPrefix(prompt, transcription.AviationPrompt), prompt)
}

// whisper.cpp keeps the end of a prompt and drops the front, so the callsign —
// the word on every transmission — is what the prompt ends on, and the station
// the pilot keyed up to is just before it.
func TestTheCallsignIsTheLastThingSaid(t *testing.T) {
	prompt := transcription.Prompt(montreal())
	assert.True(t, strings.HasSuffix(prompt, "Air Canada 21, ACA21."), prompt)
	assert.Less(t, strings.Index(prompt, "HABBS7"), strings.Index(prompt, "Montreal Centre"))
	assert.Less(t, strings.Index(prompt, "squawk"), strings.Index(prompt, "runway 06L"))
}

// A field with a hundred runway ends and stations does not push the callsign
// out: the limit drops the least important words, which are at the front.
func TestABusyFieldLosesItsVocabularyBeforeItsCallsign(t *testing.T) {
	situation := montreal()
	for range 200 {
		situation.Route = append(situation.Route, "WAYPOINT"+strings.Repeat("X", len(situation.Route)%7))
	}
	prompt := transcription.Prompt(situation)
	assert.LessOrEqual(t, len(prompt), 600)
	assert.True(t, strings.HasSuffix(prompt, "Air Canada 21, ACA21."), prompt)
	assert.Contains(t, prompt, "Montreal Centre")
}

func TestNothingKnownIsTheGenericPrompt(t *testing.T) {
	assert.Equal(t, transcription.AviationPrompt, transcription.Prompt(transcription.Situation{}))
}

// A name the route and the station share is said once.
func TestAPromptSaysEachThingOnce(t *testing.T) {
	situation := montreal()
	situation.Stations = append(situation.Stations, "MONTREAL CENTRE")
	assert.Equal(t, 1, strings.Count(strings.ToLower(transcription.Prompt(situation)), "montreal centre"))
}

// Only an operator's designator has a telephony. A tail number, or the IATA
// form a sim reports, is the callsign as written and nothing else.
func TestOnlyADesignatorIsSaidByItsTelephony(t *testing.T) {
	for _, callsign := range []string{"N172SP", "AC21", "ACA"} {
		prompt := transcription.Prompt(transcription.Situation{Callsign: callsign, Telephony: "AIR CANADA"})
		assert.NotContains(t, prompt, "Air Canada", callsign)
		assert.True(t, strings.HasSuffix(prompt, callsign+"."), prompt)
	}
}
