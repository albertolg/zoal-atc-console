package ground

import (
	"encoding/json"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// addressedAsHeard puts the callsign the pilot used at the front of a
// transmission to a flight that reports none.
//
// Into Sydney the simulator stopped reporting the callsign after landing, and
// Ground addressed nobody: ", hold position, traffic on Bravo niner", "Say
// gate.", "Continue taxi." A controller addresses an aircraft as it calls
// itself (FAA JO 7110.65 2-4-20), and the pilot had said "New Zealand 1551" on
// every call (G71). The words are the pilot's own, with the flight number said
// in groups: they name the aircraft and authorize nothing.
func addressedAsHeard(raw json.RawMessage, outcome contract.Outcome) contract.Outcome {
	if outcome.Transmission == nil {
		return outcome
	}
	heard := ""
	for _, event := range outcome.Events {
		if event.Kind != eventPilotTurnObserved {
			continue
		}
		var observed pilotTurnObserved
		if json.Unmarshal(event.Payload, &observed) == nil && observed.Callsign != "" {
			heard = observed.Callsign
		}
	}
	if heard == "" {
		if state, err := decodeState(raw); err == nil {
			heard = state.HeardCallsign
		}
	}
	spoken := heardOnTheRadio(heard)
	if spoken == "" {
		return outcome
	}
	text := strings.TrimSpace(outcome.Transmission.Text)
	if strings.HasPrefix(strings.ToLower(text), strings.ToLower(spoken)) {
		return outcome
	}
	text = strings.TrimLeft(text, ", ")
	if text != "" {
		text = strings.ToLower(text[:1]) + text[1:]
	}
	transmission := *outcome.Transmission
	transmission.Text = spoken + ", " + text
	if said := strings.TrimLeft(strings.TrimSpace(transmission.Spoken), ", "); said != "" {
		// The words the pilot hears carry the callsign they said too.
		transmission.Spoken = spoken + ", " + contract.Uncapitalised(said)
	}
	outcome.Transmission = &transmission
	return outcome
}

// heardOnTheRadio is a callsign as the pilot said it, with its words titled and
// a trailing flight number said in groups: "new zealand 1551" is "New Zealand
// fifteen fifty-one".
func heardOnTheRadio(heard string) string {
	words := strings.Fields(heard)
	if len(words) == 0 {
		return ""
	}
	for i, word := range words {
		if !allDigits(word) {
			words[i] = contract.TitleWords(word)
		}
	}
	if last := words[len(words)-1]; allDigits(last) {
		words[len(words)-1] = contract.FlightNumberInGroups(last)
	}
	return strings.Join(words, " ")
}

// allDigits reports whether a word is a number as it was written down.
func allDigits(word string) bool {
	return word != "" && strings.Trim(word, "0123456789") == ""
}
