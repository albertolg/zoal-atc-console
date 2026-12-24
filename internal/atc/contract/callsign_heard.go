package contract

import (
	"strings"
	"unicode"
)

// A callsign as a pilot says it, read back into words that can be compared with
// the one on the strip. Nothing here decides whether the two are one aircraft:
// that is asked, and answered, by the position the pilot is talking to.

// CallsignReadings are the ways the words of a transmission can be read with
// the known callsign's operator in mind: at each place the operator is named,
// in turn, the words with that name as its designator and the number after it
// as digits; and last, the words as they were said, which are all there is when
// the operator has no published telephony or is never named. So "Delta one
// forty-one" for DAL141 reads "dal 1 41" first.
//
// Only that operator's name is read, and only because the flight fact says it
// is theirs. The flight number after the name is read in the groups a
// controller says it in (FAA JO 7110.65 2-4-20), "one forty-one" and "twelve
// hundred", because that is how an airline callsign is spoken. Anywhere else
// the words are left exactly as they were, so a registration is still read one
// character at a time.
func CallsignReadings(telephony Telephony, spoken, known string) []string {
	asSaid := []string{spoken}
	if telephony == nil {
		return asSaid
	}
	designator := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(known)))
	if len(designator) < 4 {
		return asSaid
	}
	designator = designator[:3]
	name, published := telephony.Telephony(designator)
	if !published {
		return asSaid
	}
	operator := strings.Fields(strings.ToLower(name))
	words := strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(spoken), "x-ray", "xray"), func(char rune) bool {
		return char == ' ' || char == ',' || char == '.' || char == '-' || char == ';' || char == ':'
	})
	words = splitRunTogether(words, operator)
	company := CompanyWords(telephony, designator)
	var out []string
	for from := 0; from < len(words); {
		start, end, found := named(words, operator, company, from)
		if !found {
			break
		}
		read := append([]string{}, words[:start]...)
		read = append(read, strings.ToLower(designator))
		read = append(read, groupsAsDigits(words[end:])...)
		out = append(out, strings.Join(read, " "))
		from = end
	}
	return append(out, spoken)
}

// ReduceCallsign strips a callsign to what it says rather than how it was
// written, so spelling and spacing do not make one aircraft into two: "AC21",
// "ac-21" and "Alpha Charlie two one" are AC21. All of it is kept, so TEST123
// and TEST1234 never compare equal. Telephony is not read here: that is
// CallsignReadings, from the published table, never by resemblance.
func ReduceCallsign(spoken string) string {
	var reduced strings.Builder
	for word := range strings.FieldsSeq(strings.ToLower(spoken)) {
		word = strings.Trim(word, ".,;:!?-")
		// A digit or a letter said as a word is the same character. A pilot
		// says a callsign one character at a time and a transcriber writes down
		// what it hears, so "test one two three" and TEST123 are one aircraft.
		if digit, said := callsignDigits[word]; said {
			reduced.WriteString(digit)
			continue
		}
		if letter, said := SpelledLetter(word); said {
			reduced.WriteString(letter)
			continue
		}
		for _, char := range strings.ToUpper(word) {
			if unicode.IsLetter(char) || unicode.IsDigit(char) {
				reduced.WriteRune(char)
			}
		}
	}
	return reduced.String()
}

// callsignDigits are the digits as they are said in a callsign. "Twenty one" is
// deliberately absent: a number said in groups is a flight number, and is read
// only after its operator's name.
var callsignDigits = map[string]string{
	"zero": "0", "oh": "0",
	"one": "1", "wun": "1",
	"two":   "2",
	"three": "3", "tree": "3",
	"four": "4", "fower": "4",
	"five": "5", "fife": "5",
	"six":   "6",
	"seven": "7",
	"eight": "8", "ait": "8",
	"nine": "9", "niner": "9",
}

// named finds where the pilot said the operator's name: its telephony, with
// any words of its company's name either side ("air new zealand" around NEW
// ZEALAND), or two or more words its company's name starts with ("british
// airways" for SPEEDBIRD). A single company word on its own is no name: "air"
// begins half the table. It looks from the word at from onwards.
func named(words, operator []string, company []string, from int) (int, int, bool) {
	inCompany := map[string]bool{}
	for _, word := range company {
		inCompany[word] = true
	}
	for start := from; start+len(operator) <= len(words); start++ {
		if strings.Join(words[start:start+len(operator)], " ") != strings.Join(operator, " ") {
			continue
		}
		end := start + len(operator)
		for start > from && inCompany[words[start-1]] {
			start--
		}
		for end < len(words) && inCompany[words[end]] && !numeral(words[end]) {
			end++
		}
		return start, end, true
	}
	for start := from; start < len(words); start++ {
		matched := 0
		for matched < len(company) && start+matched < len(words) && words[start+matched] == company[matched] {
			matched++
		}
		if matched >= 2 {
			return start, start + matched, true
		}
	}
	return 0, 0, false
}

// splitRunTogether reads a telephony of several words written as one as the
// telephony. Out of Sydney, CCA858's "request taxi to RWY 16R/ airchina 858"
// was answered "verify callsign": the transcriber had written AIR CHINA as one
// word, and only the two words are in the table. Only the whole telephony
// joined, so "air" alone or "chinaeastern" is nothing.
func splitRunTogether(words, operator []string) []string {
	if len(operator) < 2 {
		return words
	}
	joined := strings.Join(operator, "")
	var read []string
	for _, word := range words {
		if word == joined {
			read = append(read, operator...)
			continue
		}
		read = append(read, word)
	}
	return read
}

// CompanyWords is the company a designator is assigned to, as a pilot would
// say it: the words of its published name without the corporate form, so AIR
// NEW ZEALAND LTD is "air new zealand" and DELTA AIR LINES, INC. is "delta air
// lines".
func CompanyWords(telephony Telephony, designator string) []string {
	companies, ok := telephony.(Companies)
	if !ok {
		return nil
	}
	owner, published := companies.Company(designator)
	if !published {
		return nil
	}
	var words []string
	for _, word := range strings.FieldsFunc(strings.ToLower(owner), func(char rune) bool {
		return !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9')
	}) {
		if corporateForm[word] {
			break
		}
		words = append(words, word)
	}
	return words
}

// corporateForm ends a company's name as it is said: nobody calls "Air New
// Zealand Limited fifteen fifty-one".
var corporateForm = map[string]bool{
	"ltd": true, "limited": true, "inc": true, "incorporated": true, "llc": true,
	"plc": true, "corp": true, "corporation": true, "co": true, "company": true,
	"sa": true, "s": true, "ag": true, "gmbh": true, "pty": true, "pvt": true,
	"bhd": true, "jsc": true, "pjsc": true, "ojsc": true, "spa": true, "nv": true, "bv": true,
}

// numeral is a word of a flight number, which no company word may swallow.
func numeral(word string) bool {
	if _, ok := spokenUnits[word]; ok {
		return true
	}
	if _, ok := spokenTeens[word]; ok {
		return true
	}
	if _, ok := spokenTens[word]; ok {
		return true
	}
	return word == "zero" || word == "hundred" || strings.ContainsAny(word, "0123456789")
}

// groupsAsDigits reads a flight number said in groups as digits: "one
// forty-one" is 1 41, "twelve hundred" is 12 00.
func groupsAsDigits(words []string) []string {
	out := make([]string, 0, len(words))
	for index := 0; index < len(words); index++ {
		word := words[index]
		if teen, ok := spokenTeens[word]; ok {
			out = append(out, teen)
			continue
		}
		if tens, ok := spokenTens[word]; ok {
			if index+1 < len(words) {
				if unit, ok := spokenUnits[words[index+1]]; ok {
					out = append(out, tens+unit)
					index++
					continue
				}
			}
			out = append(out, tens+"0")
			continue
		}
		switch word {
		case "hundred":
			out = append(out, "00")
			continue
		case "thousand":
			out = append(out, "000")
			continue
		}
		out = append(out, word)
	}
	return out
}

var (
	spokenTeens = map[string]string{
		"ten": "10", "eleven": "11", "twelve": "12", "thirteen": "13", "fourteen": "14",
		"fifteen": "15", "sixteen": "16", "seventeen": "17", "eighteen": "18", "nineteen": "19",
	}
	spokenTens = map[string]string{
		"twenty": "2", "thirty": "3", "forty": "4", "fifty": "5",
		"sixty": "6", "seventy": "7", "eighty": "8", "ninety": "9",
	}
	spokenUnits = map[string]string{
		"one": "1", "two": "2", "three": "3", "four": "4", "five": "5",
		"six": "6", "seven": "7", "eight": "8", "nine": "9", "niner": "9",
	}
)

// CallsignAsWritten reads a spoken callsign for the known flight's operator
// back into its designator, so "Delta one forty-one" and "Delta 141" are DAL141.
//
// This answers "did the pilot say their own callsign", never "which aircraft is
// this": only the operator the flight fact names is read (CallsignReadings).
func CallsignAsWritten(telephony Telephony, spoken, known string) string {
	return CallsignReadings(telephony, spoken, known)[0]
}

// SaysCallsign is whether a transmission says the known flight's callsign
// anywhere in it, written or spoken as its operator's telephony.
//
// Every place the operator's name appears is read, not only the first. Out of
// Toronto DAL2988 read back a taxi "via Delta Romeo, Delta, Delta three, ...,
// Delta twenty-nine eighty-eight": the first Delta was the taxiway, the
// callsign at the end stayed words, and a pilot who had just said it was asked
// to verify their callsign, 154 times (#1122).
func SaysCallsign(telephony Telephony, said, known string) bool {
	wanted := ReduceCallsign(known)
	if wanted == "" {
		return false
	}
	for _, read := range CallsignReadings(telephony, said, known) {
		if strings.Contains(ReduceCallsign(read), wanted) {
			return true
		}
	}
	return false
}

// CallsignCutShort reports a claimed callsign that is the beginning of the known
// flight's own, as written or as its operator's telephony. Whether the pilot
// said the rest of it is asked of the transmission, with SaysCallsign.
func CallsignCutShort(telephony Telephony, claimed, known string) bool {
	whole, start := ReduceCallsign(known), ReduceCallsign(claimed)
	if whole == "" || start == "" {
		return false
	}
	return strings.HasPrefix(whole, start) ||
		strings.HasPrefix(whole, ReduceCallsign(CallsignAsWritten(telephony, claimed, known)))
}
