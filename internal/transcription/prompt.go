package transcription

import (
	"slices"
	"strings"
)

// Situation is what the console already knows about the aircraft keying up,
// written the way those facts come out of the transcriber.
//
// It exists because a transcriber with no context hears the words it expects
// from English in general, and the words that matter on a frequency are the
// ones English does not have. Recorded at Toronto and Montreal on one flight,
// with the generic prompt: AC21 came back as "C21", "E21" and "a 2-1";
// Montreal Centre as "Control center" and "Montreux Center"; Toronto Ground as
// "Toronto Grant" and "Frontal ground"; the filed HABBS7 arrival as "HA BBS7",
// "HABBS-7" and "hotel alpha Bravo Bravo Syria 7". Every one of those was a
// fact the console was already holding about that flight.
//
// It is a hint and never evidence. Whisper takes its prompt as text that came
// before the audio: it moves probabilities and constrains nothing, so a name
// in here cannot be transcribed unless something in the recording sounds like
// it. That is also why nothing in here is a decision. Which station the pilot
// meant is still routing's question, and what they said is still the
// controller's.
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
// actually contains. Whisper takes an initial prompt as context rather than as
// instruction: it shifts probabilities, it does not constrain output, so this
// cannot invent a clearance that was not said.
//
// It is the whole prompt only when nothing is known about the flight; Prompt
// adds the situation after it, and a request carrying one uses that instead.
const AviationPrompt = "English air traffic control radio transmission."

// promptLimit bounds the prompt in characters.
//
// whisper.cpp keeps the last n_text_ctx/2 tokens of a prompt and drops the
// rest from the front without a word (src/whisper.cpp, max_prompt_ctx), which
// is 224 for every model in this family. ATC identifiers tokenise badly —
// HABBS7 is several tokens — so this stays well inside that rather than
// relying on the truncation, and Prompt orders what it writes so that if the
// model ever cut anything it would cut the least important part first.
const promptLimit = 600

// vocabulary is the phraseology English-trained models mishear even on clean
// audio, each one observed: "iOS" for ILS, "Squat" for squawk, "attitude" for
// altitude, "file 3330" for flight level 330.
var vocabulary = []string{
	"ILS", "RNAV", "squawk", "altimeter", "QNH", "flight level", "altitude",
	"heading", "climb and maintain", "descend and maintain", "hold short",
	"line up and wait", "cleared for takeoff", "cleared to land",
}

// Prompt writes a situation as the text whisper conditions on.
//
// Most important last. whisper.cpp truncates a prompt from the front, and v1
// built its prompt the other way round — generic words first, callsign after
// up to three thousand characters of airports — so on any busy field its
// callsign was the part the model never saw. The callsign is the word on every
// transmission, so it is the one the prompt ends on.
//
// An empty situation is the generic prompt exactly, so a console that knows
// nothing transcribes as it did.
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
