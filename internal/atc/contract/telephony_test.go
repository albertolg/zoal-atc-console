package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot may name an operator by its telephony or its company, and the table
// knows which designators publish those words (FAA JO 7110.65 2-4-20). That
// tells a real name from a garbled one.
func TestANameASaidIsTheOperatorsItNames(t *testing.T) {
	// What the published table answers for these names.
	operators := table{
		"aircanada": []string{"ACA"},
		"speedbird": []string{"BAW"},
	}

	assert.Equal(t, []string{"ACA"}, contract.NamedOperators(operators, "AIR CANADA"))
	assert.Equal(t, []string{"ACA"}, contract.NamedOperators(operators, "Air  Canada "))
	assert.Equal(t, []string{"BAW"}, contract.NamedOperators(operators, "speedbird"))

	// A name nobody publishes is nobody's.
	assert.Empty(t, contract.NamedOperators(operators, "AIR FRANCE"))
	// Words with no letters or digits in them are not looked up.
	assert.Empty(t, contract.NamedOperators(operators, "  "))
	assert.Empty(t, contract.NamedOperators(operators, ".,-!"))

	// A table that answers only telephony names no operator, and neither does
	// an empty one.
	assert.Empty(t, contract.NamedOperators(&telephonyOnly{}, "AIR CANADA"))
	assert.Empty(t, contract.NamedOperators(table{}, "AIR CANADA"))
}

// Names are compared without the corporate form at their end.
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

	// Only the end is dropped.
	assert.NotEqual(t, "air", contract.OperatorKey("AIR COMPANY CAAS"))
	assert.Equal(t, "aircompanycaas", contract.OperatorKey("AIR COMPANY CAAS"))

	// A name that is nothing but a corporate form is kept.
	assert.Equal(t, "ltd", contract.OperatorKey("LTD"))

	// A parenthesis that never closes takes the rest of the name with it.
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
