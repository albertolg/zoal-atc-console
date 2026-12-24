package contract

import (
	"strings"
	"unicode"
)

// Telephony answers how an aircraft operator is called on the radio: the
// telephony designator ICAO assigns to its three-letter designator — DELTA for
// DAL, SPEEDBIRD for BAW, AIR CANADA for ACA.
//
// It is a published fact about an operator rather than a decision, and no
// controller holds it. A written callsign is the designator and the flight
// number, "DAL141"; the one a controller says and a pilot answers to is the
// telephony and the number, "Delta one forty-one" (FAA JO 7110.65 2-4-20). A
// designator with no published telephony, and a callsign that is not a
// designator at all, answer false, and are spelled.
type Telephony interface {
	Telephony(designator string) (string, bool)
}

// Companies answers which company a designator is assigned to, where the
// table publishes it: AIR NEW ZEALAND LTD for ANZ. It is optional on a
// Telephony. A controller still says the telephony, "New Zealand fifteen
// fifty-one" (FAA JO 7110.65 2-4-20). The company is how it recognises a pilot
// who names themselves by it, "Air New Zealand fifteen fifty-one", as the
// aircraft it is working.
type Companies interface {
	Company(designator string) (string, bool)
}

// TelephonyFunc adapts a function, for tests and small compositions.
type TelephonyFunc func(designator string) (string, bool)

func (f TelephonyFunc) Telephony(designator string) (string, bool) { return f(designator) }

// Operators answers which designators publish a name, as their telephony or
// as their company: UAL for "United" and for "United Airlines", CCA for "Air
// China" and for "airchina". The name is compared as OperatorKey reads it. It
// is optional on a Telephony, and the reverse of it: what it is for is telling
// a name a pilot said cleanly, which is somebody's, from words the transcriber
// garbled, which are nobody's.
type Operators interface {
	Operators(name string) []string
}

// NamedOperators is the designators that publish words as their telephony or
// company name, or none where the table does not answer the question or
// nobody publishes them. It names operators and nothing more: whether one of
// them is the aircraft a controller is working is the controller's question.
func NamedOperators(telephony Telephony, words string) []string {
	operators, ok := telephony.(Operators)
	if !ok || OperatorKey(words) == "" {
		return nil
	}
	return operators.Operators(words)
}

// OperatorKey is a name as operator names are compared: its letters and
// digits in lower case, every word run together, and a company's corporate
// form dropped from its end. "AIR CHINA", "Air China" and "airchina" are one
// key, and so are "UNITED AIRLINES, INC. (CHICAGO, IL)" and "united
// airlines": a parenthesis is where the company is, which nobody says. Only
// the end: AIR COMPANY CAAS is not "air".
func OperatorKey(name string) string {
	for {
		open := strings.Index(name, "(")
		if open < 0 {
			break
		}
		closing := strings.Index(name[open:], ")")
		if closing < 0 {
			name = name[:open]
			break
		}
		name = name[:open] + " " + name[open+closing+1:]
	}
	words := strings.FieldsFunc(strings.ToLower(name), func(char rune) bool {
		return !unicode.IsLetter(char) && !unicode.IsDigit(char)
	})
	for len(words) > 1 && corporateForm[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	return strings.Join(words, "")
}
