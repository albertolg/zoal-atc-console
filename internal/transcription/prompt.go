package transcription

import (
	"slices"
	"strings"
)

// Situation is what the console already knows about the aircraft keying up,
// written the way those facts come out of the transcriber.
//
// A transcriber with no context hears the words it expects from English in
// general, and mishears the callsigns, station names and procedures that matter
// most on a frequency.
//
// It is a hint and never evidence. Whisper takes its prompt as text that came
// before the audio: it moves probabilities and constrains nothing. Which
// station the pilot meant is still routing's question, and what they said is
// still the controller's.
type Situation struct {
	// Callsign is the written callsign, "AC21", and Telephony the operator's
	// published radio name when it has one, "Air Canada".
	Callsign  string
	Telephony string
	// Station is the position on the channel the pilot keyed up on, by its
	// published name: who they are most likely saying first.
	Station string
	// Stations are the other positions published at the field, with their
	// channels, because a pilot reads back the next one.
	Stations    []string
	Frequencies []string
	// Places are the cities and airports the flight is between or at.
	Places  []string
	Runways []string
	// Route is the filed route: procedures and fixes, as filed.
	Route []string
}

// AviationPrompt biases decoding towards the words a radio transmission
// contains. It is the whole prompt only when nothing is known about the flight;
// Prompt adds the situation after it.
const AviationPrompt = "English air traffic control radio transmission."

// promptLimit bounds the prompt in characters.
//
// whisper.cpp keeps the last n_text_ctx/2 tokens of a prompt and silently drops
// the rest from the front (src/whisper.cpp, max_prompt_ctx), which is 224 for
// every model in this family. ATC identifiers such as HABBS7 take several
// tokens each, so this stays well inside that rather than relying on the
// truncation.
const promptLimit = 600

// vocabulary is the phraseology English-trained models mishear even on clean
// audio, such as "iOS" for ILS or "Squat" for squawk.
var vocabulary = []string{
	"ILS", "RNAV", "squawk", "altimeter", "QNH", "flight level", "altitude",
	"heading", "climb and maintain", "descend and maintain", "hold short",
	"line up and wait", "cleared for takeoff", "cleared to land",
}

// Prompt writes a situation as the text whisper conditions on.
//
// The most important comes last, because whisper.cpp truncates a prompt from
// the front. The callsign is on every transmission, so the prompt ends on it.
//
// An empty situation is AviationPrompt exactly.
func Prompt(situation Situation) string {
	var runways []string
	for _, runway := range situation.Runways {
		if runway = strings.TrimSpace(runway); runway != "" {
			runways = append(runways, "runway "+runway)
		}
	}
	var callsign []string
	if written := strings.TrimSpace(situation.Callsign); written != "" {
		callsign = append(callsign, spokenCallsign(written, situation.Telephony), written)
	}
	// Most important first, for the limit; written out in the reverse order.
	groups := [][]string{
		callsign,
		{situation.Station},
		situation.Stations,
		situation.Places,
		situation.Route,
		runways,
		situation.Frequencies,
		vocabulary,
	}

	seen := map[string]bool{}
	kept := make([][]string, len(groups))
	length := len(AviationPrompt)
	situated := false
admit:
	for index, group := range groups {
		for _, part := range group {
			part = strings.TrimSpace(part)
			key := strings.ToLower(part)
			if part == "" || seen[key] {
				continue
			}
			if length+len(part)+2 > promptLimit {
				break admit
			}
			seen[key] = true
			kept[index] = append(kept[index], part)
			length += len(part) + 2
			situated = situated || index < len(groups)-1
		}
	}
	if !situated {
		return AviationPrompt
	}
	var parts []string
	for _, group := range slices.Backward(kept) {
		parts = append(parts, group...)
	}
	return AviationPrompt + " " + strings.Join(parts, ", ") + "."
}

// spokenCallsign is a designator callsign as it is said, "Air Canada 21" for
// ACA21, or nothing when it is not one. Whisper writes numbers as digits, so
// the number stays as written.
func spokenCallsign(callsign, telephony string) string {
	telephony = strings.TrimSpace(telephony)
	if telephony == "" || len(callsign) < 4 {
		return ""
	}
	for _, letter := range callsign[:3] {
		if letter < 'A' || letter > 'Z' {
			return ""
		}
	}
	number := callsign[3:]
	if number[0] < '0' || number[0] > '9' {
		return ""
	}
	words := strings.Fields(strings.ToLower(telephony))
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ") + " " + number
}
