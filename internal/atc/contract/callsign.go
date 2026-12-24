package contract

import "strings"

// RadioCallsign is how a written callsign is said on the radio (FAA JO 7110.65
// 2-4-20).
//
// An operator's three-letter designator is said as its published telephony and
// the flight number in group form: DAL141 is "Delta one forty-one", ACA1200 is
// "Air Canada twelve hundred", UAL101 is "United one zero one". Anything else —
// a registration, an IATA code, a designator with no telephony assigned — is
// spelled: AC21 is "Alpha Charlie two one". With no table to read the written
// callsign is left as it is, because there is nothing to say it from.
func RadioCallsign(telephony Telephony, written string) string {
	compact := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(written)))
	if compact == "" || telephony == nil {
		return written
	}
	if len(compact) > 3 && callsignLettersOnly(compact[:3]) && callsignDigitsOnly(compact[3:4]) {
		if spoken, published := telephony.Telephony(compact[:3]); published {
			number := compact[3:]
			if callsignDigitsOnly(number) {
				return TitleWords(spoken) + " " + FlightNumberInGroups(number)
			}
			return TitleWords(spoken) + " " + SpellOut(number)
		}
	}
	return SpellOut(compact)
}

// OnTheRadio says the callsign at the front of a transmission the way it is
// said rather than the way it is written. Only there: a strip, a coordination
// and an event keep the written callsign, which is what other positions match
// on.
func OnTheRadio(telephony Telephony, input Input, outcome Outcome) Outcome {
	written := strings.TrimSpace(input.Flight.Callsign)
	if outcome.Transmission == nil || written == "" {
		return outcome
	}
	transmission := *outcome.Transmission
	prefix := written + ", "
	if spoken := RadioCallsign(telephony, written); spoken != written && strings.HasPrefix(transmission.Text, prefix) {
		transmission.Text = spoken + ", " + strings.TrimPrefix(transmission.Text, prefix)
	}
	if transmission.Spoken != "" {
		// The pilot's language says the callsign its own way: the telephony
		// and the alphabet are the same, the digits are not.
		if spoken := transmission.Language.Callsign(telephony, written); spoken != written && strings.HasPrefix(transmission.Spoken, prefix) {
			transmission.Spoken = spoken + ", " + strings.TrimPrefix(transmission.Spoken, prefix)
		}
	}
	outcome.Transmission = &transmission
	return outcome
}

// FlightNumberInGroups is a flight number said in groups, as 7110.65 2-4-20
// shows it: "fifty-two", "one hundred", "one zero one", "ten zero four",
// "thirty fifteen". A leading zero, or more than four digits, is said one digit
// at a time.
func FlightNumberInGroups(number string) string {
	if number == "" {
		return ""
	}
	if number[0] == '0' || len(number) > 4 {
		return callsignEachDigit(number)
	}
	switch len(number) {
	case 1:
		return callsignEachDigit(number)
	case 2:
		return callsignPair(number)
	case 3:
		switch {
		case number[1:] == "00":
			return callsignEachDigit(number[:1]) + " hundred"
		case number[1] == '0':
			return callsignEachDigit(number)
		default:
			return callsignEachDigit(number[:1]) + " " + callsignPair(number[1:])
		}
	default:
		switch {
		case number[2:] == "00":
			return callsignPair(number[:2]) + " hundred"
		case number[2] == '0':
			return callsignPair(number[:2]) + " zero " + callsignEachDigit(number[3:])
		default:
			return callsignPair(number[:2]) + " " + callsignPair(number[2:])
		}
	}
}

// callsignPair is two digits said as one number: "ten", "forty-one", "twenty".
func callsignPair(pair string) string {
	if pair[0] == '0' {
		return "zero " + callsignEachDigit(pair[1:])
	}
	if pair[0] == '1' {
		return callsignTeens[pair[1]-'0']
	}
	tens := callsignTens[pair[0]-'0']
	if pair[1] == '0' {
		return tens
	}
	return tens + "-" + callsignUnits[pair[1]-'0']
}

func callsignEachDigit(digits string) string {
	words := make([]string, 0, len(digits))
	for _, char := range digits {
		if char >= '0' && char <= '9' {
			words = append(words, spokenDigitWords[char-'0'])
		}
	}
	return strings.Join(words, " ")
}

// SpellOut is a callsign said a character at a time: letters in the
// ICAO alphabet, digits one by one.
func SpellOut(value string) string {
	words := make([]string, 0, len(value))
	for _, char := range strings.ToUpper(value) {
		switch {
		case char >= 'A' && char <= 'Z':
			words = append(words, callsignAlphabet[char-'A'])
		case char >= '0' && char <= '9':
			words = append(words, spokenDigitWords[char-'0'])
		}
	}
	return strings.Join(words, " ")
}

// TitleWords is a published telephony as it is written in a sentence:
// AIR CANADA is "Air Canada".
func TitleWords(spoken string) string {
	words := strings.Fields(strings.ToLower(spoken))
	for index, word := range words {
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

func callsignLettersOnly(value string) bool {
	for _, char := range value {
		if char < 'A' || char > 'Z' {
			return false
		}
	}
	return value != ""
}

func callsignDigitsOnly(value string) bool {
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return value != ""
}

var (
	callsignUnits    = [10]string{"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
	callsignTeens    = [10]string{"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	callsignTens     = [10]string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	callsignAlphabet = [26]string{
		"Alfa", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot", "Golf", "Hotel", "India",
		"Juliett", "Kilo", "Lima", "Mike", "November", "Oscar", "Papa", "Quebec", "Romeo",
		"Sierra", "Tango", "Uniform", "Victor", "Whiskey", "X-ray", "Yankee", "Zulu",
	}
)
