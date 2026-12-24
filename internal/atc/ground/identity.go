package ground

import (
	"slices"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A stated callsign is evidence, never an instruction to reassign the flight.
// Ground compares it with the simulator's flight identity and refuses routine
// authority when the two disagree. Omission remains ordinary after contact;
// pilots do not repeat their callsign in every exchange.
func spokenIdentityMatches(telephony contract.Telephony, input contract.Input, judged judgement) (bool, string) {
	claimed := contract.ReduceCallsign(slot(judged, "callsign"))
	if claimed == "" {
		return true, ""
	}
	known := contract.ReduceCallsign(input.Flight.Callsign)
	if known == "" || claimed == known ||
		contract.ReduceCallsign(contract.CallsignAsWritten(telephony, slot(judged, "callsign"), input.Flight.Callsign)) == known {
		// Spelled out, or said as the operator's telephony: either is the
		// pilot saying their own callsign.
		return true, ""
	}
	// Cut short by the model and the rest filed elsewhere: "We will hold
	// position, delta alpha Lima, 114" came back as callsign "delta alpha Lima"
	// and hold short "114", and Ground asked a pilot who had just said their
	// callsign to verify it. A claim that is the start of this flight's
	// callsign, with the whole callsign in what the pilot said, is the pilot
	// saying it. A claim that is not the start of it is still someone else.
	if truncated(telephony, input, slot(judged, "callsign")) {
		return true, ""
	}
	if clipped(telephony, input, slot(judged, "callsign")) {
		return true, ""
	}
	if garbledLetters(telephony, input, slot(judged, "callsign")) {
		return true, ""
	}
	return false, slot(judged, "callsign")
}

// garbledLetters is a claim with this flight's number whole and its letters
// lost to the transcriber, when nothing else in reach flies that number.
//
// Into Van Nuys FB14 was heard as "Socal Approach, 14", "FOXTRABRO 14" and
// "Puck Trout, Bravo 14" in turn, and Ground answered "verify callsign" three
// times in five minutes, to the only aircraft there numbered 14, each time
// while it was holding where it had been told to. The transmission came from
// this aircraft's own radio; what "verify callsign" asks is whether the pilot
// answered for somebody else, and with no other fourteen in reach there is
// nobody else they could have meant. Letters said cleanly that are not this
// callsign's ("Delta 14", "DAL14" for FB14) are another aircraft all the same,
// and a different number is always one.
//
// So is another operator's published name. "United 114" from DAL114 is a
// word of more than three letters that spells nothing, but it was not
// garbled: UNITED is UAL's telephony, and a pilot saying it is answering for a
// United flight whether or not one is in the picture yet (#1437). Delivery
// refuses the same words. The name is the whole of what comes before the
// number, so "Socal Approach" is still the transcriber's.
func garbledLetters(telephony contract.Telephony, input contract.Input, claimedWords string) bool {
	known := contract.ReduceCallsign(input.Flight.Callsign)
	number := trailingDigits(known)
	claimed := contract.ReduceCallsign(contract.CallsignAsWritten(telephony, claimedWords, input.Flight.Callsign))
	if len(number) < 2 || len(known) == len(number) || trailingDigits(claimed) != number {
		return false
	}
	if namesTheOperator(telephony, input.Flight.Callsign, claimedWords) {
		// A word of the operator's name is said on purpose, not garbled:
		// whether a piece of it is this pilot is clipped's question.
		return false
	}
	if namesAnotherOperator(telephony, known, claimedWords) {
		return false
	}
	letters, garbled := claimedLetters(claimedWords)
	if strings.ContainsAny(letters, "0123456789") {
		// Digits before the number are a different number.
		return false
	}
	ours := strings.TrimSuffix(known, number)
	if !garbled && letters != "" && !strings.HasPrefix(ours, letters) && !strings.HasSuffix(ours, letters) {
		return false
	}
	for _, track := range input.World.Tracks {
		other := contract.ReduceCallsign(track.Callsign)
		if other != "" && other != known && trailingDigits(other) == number {
			return false
		}
	}
	return true
}

// namesTheOperator is a claim holding a word of this flight's operator's
// telephony or company name: "China" of AIR CHINA.
func namesTheOperator(telephony contract.Telephony, callsign, claimedWords string) bool {
	designator := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(callsign)))
	if telephony == nil || len(designator) < 4 {
		return false
	}
	name, published := telephony.Telephony(designator[:3])
	if !published {
		return false
	}
	operator := map[string]bool{}
	for word := range strings.FieldsSeq(strings.ToLower(name)) {
		operator[word] = true
	}
	for _, word := range contract.CompanyWords(telephony, designator[:3]) {
		operator[word] = true
	}
	for token := range strings.FieldsSeq(strings.ToLower(claimedWords)) {
		if operator[strings.Trim(token, ",.")] {
			return true
		}
	}
	return false
}

// namesAnotherOperator is a claim whose words before the flight number are
// the published telephony or company name of an operator other than this
// flight's: "United" or "united airlines" for DAL114, "airchina" for DAL858.
// A name this flight's own operator publishes is never another's, though
// another operator publish it too.
//
// A facility's own word is not taken as an operator's, though some operator
// publishes it: APPROACH is ZAZ's, TOWER ZTZ's, DELIVERY CSD's and RADIO YSY's,
// and "Socal Approach, 14" showed the model keeping the station it was called
// as in the callsign. "Tower, 14" is a pilot calling a tower, not a ZTZ flight.
func namesAnotherOperator(telephony contract.Telephony, known, claimedWords string) bool {
	before := wordsBeforeNumber(claimedWords)
	for word := range strings.FieldsSeq(before) {
		if facilityWords[word] {
			return false
		}
	}
	operators := contract.NamedOperators(telephony, before)
	if len(operators) == 0 {
		return false
	}
	return len(known) < 4 || !slices.Contains(operators, known[:3])
}

// facilityWords are what a station is called by, which the model sometimes
// leaves in front of a callsign.
var facilityWords = map[string]bool{
	"approach": true, "tower": true, "ground": true, "delivery": true, "clearance": true,
	"departure": true, "center": true, "centre": true, "radio": true, "control": true,
	"arrival": true, "director": true, "terminal": true, "ramp": true, "apron": true, "radar": true,
}

// wordsBeforeNumber is what a claimed callsign says before its first digit or
// number word: "United" of "United one fourteen" and of "United114".
func wordsBeforeNumber(claimedWords string) string {
	var before []string
	for token := range strings.FieldsSeq(claimedWords) {
		word := strings.Trim(strings.ToLower(token), ",.")
		first, _, _ := strings.Cut(word, "-")
		if surfaceDigits[first] != "" || surfaceCardinals[first] != "" || surfaceTens[first] != 0 {
			break
		}
		if cut := strings.IndexFunc(word, unicode.IsDigit); cut >= 0 {
			before = append(before, word[:cut])
			break
		}
		before = append(before, word)
	}
	return strings.Join(before, " ")
}

// claimedLetters is what comes before the flight number in a claimed callsign,
// read as letters, and whether any of it is a word that spells nothing: not a
// phonetic letter, a spoken digit, or a written group of three letters or
// fewer. "foxtrabro" and "puck trout" are the transcriber's; "delta" and "DAL"
// are somebody's letters.
func claimedLetters(claimedWords string) (string, bool) {
	var letters strings.Builder
	garbled := false
	for token := range strings.FieldsSeq(claimedWords) {
		token = strings.Trim(strings.ToLower(token), ",.")
		if letter, spelled := contract.SpelledLetter(token); spelled {
			letters.WriteString(letter)
			continue
		}
		switch {
		case token == "":
		case surfaceDigits[token] != "":
			letters.WriteString(surfaceDigits[token])
		default:
			alpha, digits := "", ""
			for _, char := range strings.ToUpper(token) {
				switch {
				case unicode.IsLetter(char):
					alpha += string(char)
				case unicode.IsDigit(char):
					digits += string(char)
				}
			}
			if len(alpha) > 3 {
				garbled = true
			} else {
				letters.WriteString(alpha)
			}
			letters.WriteString(digits)
		}
	}
	return strings.TrimRight(letters.String(), "0123456789"), garbled
}

// clipped is a claimed callsign that is the end of this flight's own as the
// pilot said it, in a transmission that says the whole of it.
//
// Out of Sydney, "Sydney Grand Air China 858, request taxi to RWY 16R" came
// back as callsign "China 858": the model took "Grand Air" for the facility,
// and Ground asked a pilot who had just said their callsign in full to verify
// it. The pilot said AIR CHINA 858, which is CCA858, and what the model kept
// of it is a piece of that. A claim that is not a piece of what this pilot
// said, or a transmission that never says this flight's callsign, is still
// somebody else.
func clipped(telephony contract.Telephony, input contract.Input, claimedWords string) bool {
	known := contract.ReduceCallsign(input.Flight.Callsign)
	claimed := contract.ReduceCallsign(claimedWords)
	number := trailingDigits(known)
	if telephony == nil || known == "" || claimed == "" || input.Transcript == nil || number == "" ||
		len(known) < 4 || !strings.HasSuffix(claimed, number) {
		return false
	}
	name, published := telephony.Telephony(known[:3])
	if !published {
		return false
	}
	if !strings.HasSuffix(contract.ReduceCallsign(name)+number, claimed) {
		return false
	}
	for _, said := range []string{input.Transcript.Text, digitHomophones(input.Transcript.Text)} {
		if contract.SaysCallsign(telephony, said, input.Flight.Callsign) {
			return true
		}
	}
	return false
}

// trailingDigits is a callsign's flight number: 858 of CCA858.
func trailingDigits(callsign string) string {
	cut := len(callsign)
	for cut > 0 && callsign[cut-1] >= '0' && callsign[cut-1] <= '9' {
		cut--
	}
	return callsign[cut:]
}

func needsSettledIdentity(said intent) bool {
	switch said {
	case intentTaxiRequest, intentTaxiDetail, intentCrossingRequest, intentProgressive,
		intentOffRoute, intentReadback, intentHoldShortReport, intentUnable, intentQuestion:
		return true
	default:
		// Distress and urgency are answered whoever calls. Contact and a radio
		// check create no movement authority.
		return false
	}
}

// truncated is a claimed callsign that is the beginning of this flight's own,
// said in full somewhere in the transcript.
func truncated(telephony contract.Telephony, input contract.Input, claimedWords string) bool {
	if input.Transcript == nil || !contract.CallsignCutShort(telephony, claimedWords, input.Flight.Callsign) {
		return false
	}
	for _, said := range []string{input.Transcript.Text, digitHomophones(input.Transcript.Text)} {
		if contract.SaysCallsign(telephony, said, input.Flight.Callsign) {
			return true
		}
	}
	return false
}

// digitHomophones reads a word the transcriber wrote for a spoken "one" right
// after a digit as the digit. Into Toronto "Toronto Ground, Air Canada 2 run,
// request taxi to gate 253" was "Air Canada two-one" heard as "2 run", and
// Ground answered "verify callsign" to the only Air Canada on the frequency
// (G59). Only after a digit, so a pilot asking to run something is not a one.
func digitHomophones(said string) string {
	tokens := strings.Fields(said)
	for i := 1; i < len(tokens); i++ {
		word := strings.Trim(strings.ToLower(tokens[i]), ",.")
		if word != "run" && word != "won" {
			continue
		}
		previous := strings.Trim(tokens[i-1], ",.")
		if previous != "" && unicode.IsDigit(rune(previous[len(previous)-1])) {
			tokens[i] = "one" + strings.TrimLeft(tokens[i], "RrUuNnWwOo")
		}
	}
	return strings.Join(tokens, " ")
}
