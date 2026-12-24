package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transcriber writes what it heard, and what it heard is sometimes a name
// rather than a callsign: a pilot who says "Air Canada twenty-two" or "Speedbird
// twenty-two" is naming their operator, and the table knows which designators
// publish those words (FAA JO 7110.65 2-4-20, ICAO Doc 8643 telephony). Telling
// a real name from a garbled one is the whole point: only the first is
// somebody's.
func TestANameASaidIsTheOperatorsItNames(t *testing.T) {
	// What the published table answers for these names.
	operators := table{
		"aircanada": []string{"ACA"},
		"speedbird": []string{"BAW"},
	}

	assert.Equal(t, []string{"ACA"}, contract.NamedOperators(operators, "AIR CANADA"))
	assert.Equal(t, []string{"ACA"}, contract.NamedOperators(operators, "Air  Canada "))
	assert.Equal(t, []string{"BAW"}, contract.NamedOperators(operators, "speedbird"))

	// A name nobody publishes is nobody's, and a garbled transcription is one.
	assert.Empty(t, contract.NamedOperators(operators, "AIR FRANCE"))
	// Words with no letters and digits in them are not a name to look up, so
	// the table is not asked at all.
	assert.Empty(t, contract.NamedOperators(operators, "  "))
	assert.Empty(t, contract.NamedOperators(operators, ".,-!"))

	// A table that only answers the telephony question does not answer this one,
	// and a table with nothing in it does not either.
	assert.Empty(t, contract.NamedOperators(&telephonyOnly{}, "AIR CANADA"))
	assert.Empty(t, contract.NamedOperators(table{}, "AIR CANADA"))
}

// Two names are the same operator when they are compared this way, which is why
// a controller can tell "United Airlines" from "airline United". Only the end is
// dropped: AIR COMPANY CAAS is not "air".
func TestANameIsComparedWithItsCorporateFormDropped(t *testing.T) {
	for _, test := range []struct {
		name string
		one  string
		two  string
	}{
		{"the same operator, written three ways", "AIR CHINA", "airchina"},
		{"case and punctuation are not part of a name", "United Airlines", "UNITED.AIRLINES"},
		{"the corporate form is dropped", "UNITED AIRLINES, INC.", "UNITED AIRLINES"},
		{"the company is where the parenthesis is, which nobody says",
			"UNITED AIRLINES, INC. (CHICAGO, IL)", "UNITED AIRLINES"},
		{"a corporate form is dropped as far as it goes", "AIR CANADA LIMITED", "AIR CANADA LTD"},
		{"a hyphenated name is one name", "AIR-CANADA", "AIR CANADA"},
		{"a number belongs to the name, not to the punctuation", "AIR CANADA 22", "AIR-CANADA 22"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, contract.OperatorKey(test.one), contract.OperatorKey(test.two))
		})
	}

	// Only the end is corporate. Dropping a word from the front would make every
	// airline beginning "air" the same airline.
	assert.NotEqual(t, "air", contract.OperatorKey("AIR COMPANY CAAS"))
	assert.Equal(t, "aircompanycaas", contract.OperatorKey("AIR COMPANY CAAS"))

	// A name that is nothing but a corporate form is still a word somebody
	// said, not nothing.
	assert.Equal(t, "ltd", contract.OperatorKey("LTD"))

	// A parenthesis that never closes takes the rest of the name with it rather
	// than keeping half of a place.
	assert.Equal(t, "aircanada", contract.OperatorKey("AIR CANADA (VANCOUVER"))

	// Nothing said is nothing to compare.
	assert.Empty(t, contract.OperatorKey(""))
	assert.Empty(t, contract.OperatorKey("  ,.- "))
}

// table answers both halves of the operator question, as the published one does.
type table map[string][]string

func (t table) Telephony(designator string) (string, bool) {
	for name, operators := range t {
		if len(operators) > 0 && operators[0] == designator {
			return name, true
		}
	}
	return "", false
}

func (t table) Operators(name string) []string { return t[contract.OperatorKey(name)] }

// telephonyOnly answers how an operator is called and nothing about who says it.
type telephonyOnly struct{}

func (*telephonyOnly) Telephony(string) (string, bool) { return "", false }
