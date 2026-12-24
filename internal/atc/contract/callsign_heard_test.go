package contract_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// companies is a table of operators and their companies, as FAA JO 7340.2
// publishes them.
type companies map[string][2]string

func (c companies) Telephony(designator string) (string, bool) {
	row, found := c[designator]
	return row[0], found
}

func (c companies) Company(designator string) (string, bool) {
	row, found := c[designator]
	return row[1], found && row[1] != ""
}

func operators() companies {
	return companies{
		"ANZ": {"NEW ZEALAND", "AIR NEW ZEALAND LTD"},
		"BAW": {"SPEEDBIRD", "BRITISH AIRWAYS"},
		"CCA": {"AIR CHINA", "AIR CHINA LIMITED"},
		"DAL": {"DELTA", "DELTA AIR LINES, INC."},
	}
}

func TestACompanyIsNamedWithoutItsCorporateForm(t *testing.T) {
	assert.Equal(t, []string{"air", "new", "zealand"}, contract.CompanyWords(operators(), "ANZ"))
	assert.Equal(t, []string{"delta", "air", "lines"}, contract.CompanyWords(operators(), "DAL"))
	assert.Empty(t, contract.CompanyWords(operators(), "UAL"), "not in the table")
	assert.Empty(t, contract.CompanyWords(contract.TelephonyFunc(func(string) (string, bool) {
		return "DELTA", true
	}), "DAL"), "a table with no companies")
}

func TestAFlightNumberSaidInGroupsIsItsDigits(t *testing.T) {
	for said, read := range map[string]string{
		"delta one forty-one":     "dal one 41",
		"delta twelve hundred":    "dal 12 00",
		"delta two thousand":      "dal two 000",
		"delta twenty nine fifty": "dal 29 50",
		"delta one zero four":     "dal one zero four",
		"delta 141":               "dal 141",
	} {
		assert.Equal(t, read, contract.CallsignReadings(operators(), said, "DAL141")[0], said)
	}
}

// The operator is read wherever it is named, in turn, and the words as they
// were said are always the last reading.
func TestEveryMentionOfTheOperatorIsAReading(t *testing.T) {
	said := "via Delta three, Delta twenty-nine eighty-eight"
	assert.Equal(t, []string{
		"via dal three delta 29 88",
		"via delta three dal 29 88",
		said,
	}, contract.CallsignReadings(operators(), said, "DAL2988"))
}

func TestAnOperatorIsNamedByItsTelephonyOrItsCompany(t *testing.T) {
	for _, tc := range []struct{ known, said, read string }{
		{"CCA858", "Air China 858", "cca 858"},
		{"CCA858", "airchina 858", "cca 858"},
		{"ANZ1551", "Air New Zealand 1551", "anz 1551"},
		{"ANZ1551", "newzealand 1551", "anz 1551"},
		{"BAW12", "British Airways 12", "baw 12"},
		// One word of a name, or another operator, is nobody's.
		{"CCA858", "China 858", "China 858"},
		{"CCA858", "chinaeastern 858", "chinaeastern 858"},
		{"ANZ1551", "Air 1551", "Air 1551"},
		{"DAL114", "United 114", "United 114"},
		// Nothing to read it with.
		{"UAL114", "United 114", "United 114"},
		{"N5X", "Delta 5", "Delta 5"},
	} {
		assert.Equal(t, tc.read, contract.CallsignReadings(operators(), tc.said, tc.known)[0], tc.said)
	}
	assert.Equal(t, []string{"Delta 114"}, contract.CallsignReadings(nil, "Delta 114", "DAL114"))
}

func TestACallsignIsReducedToWhatItSays(t *testing.T) {
	for said, reduced := range map[string]string{
		"AC21": "AC21", "ac-21": "AC21", "AC 21": "AC21", "Alpha Charlie two one": "AC21",
		"Alfa Charlie two one?": "AC21", "november five x-ray.": "N5X",
		"test one two three four": "TEST1234", "": "",
	} {
		assert.Equal(t, reduced, contract.ReduceCallsign(said), said)
	}
}

// Sharing this is safe only while it holds nothing a position decides. Code two
// seats share collects the policy of whichever seat needed something last, so
// naming one of them here is where that would start.
func TestHearingACallsignNamesNoPosition(t *testing.T) {
	source, err := os.ReadFile("callsign_heard.go")
	require.NoError(t, err)
	for _, role := range append([]string{"role", "intent"}, controllerPackages...) {
		assert.NotRegexp(t, regexp.MustCompile(`(?i)\b`+role+`\b`), string(source))
	}
}
