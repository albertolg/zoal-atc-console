package airline_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestThePublishedTelephony(t *testing.T) {
	table := airline.Designators()
	for designator, want := range map[string]string{
		"DAL": "DELTA", "ACA": "AIR CANADA", "JZA": "JAZZ", "WJA": "WESTJET",
		"BAW": "SPEEDBIRD", "AFR": "AIRFRANS", "dal": "DELTA",
	} {
		got, found := table.Telephony(designator)
		assert.True(t, found, designator)
		assert.Equal(t, want, got, designator)
	}
	assert.Contains(t, table.Version, "7340.2P")
}

// "AC" is Air Canada's IATA code, which is not ICAO's and is not in the FAA's
// list; a designator with no telephony assigned is not one either.
func TestWhatIsNotAPublishedTelephony(t *testing.T) {
	table := airline.Designators()
	for _, designator := range []string{"AC", "N12", "", "TFU"} {
		_, found := table.Telephony(designator)
		assert.False(t, found, designator)
	}
}

func TestTheCompanyIsPublishedWithTheTelephony(t *testing.T) {
	table := airline.Designators()
	spoken, found := table.Telephony("ANZ")
	require.True(t, found)
	assert.Equal(t, "NEW ZEALAND", spoken)
	company, found := table.Company("ANZ")
	require.True(t, found)
	assert.Equal(t, "AIR NEW ZEALAND LTD", company)
	var _ contract.Companies = table
}

// The country is the operator's, from the same table: an AI pilot speaks
// English with its accent (#1059).
func TestTheCountryIsPublishedWithTheTelephony(t *testing.T) {
	table := airline.Designators()
	for designator, want := range map[string]string{
		"AFR": "FRA", "JZA": "CAN", "BAW": "GBR", "DAL": "USA", "DLH": "DEU", "CSN": "CHN", "ANZ": "NZL",
	} {
		country, found := table.Country(designator)
		assert.True(t, found, designator)
		assert.Equal(t, want, country, designator)
	}
	_, found := table.Country("ZZZ")
	assert.False(t, found, "no such designator")
}

func TestDesignatorsIsParsedOnce(t *testing.T) {
	if airline.Designators() != airline.Designators() {
		t.Fatal("each call parsed the table again")
	}
}

// A name said cleanly is somebody's: the table answers whose, from the
// telephony or the company, however it is spelled or spaced (#1437).
func TestTheOperatorsPublishingAName(t *testing.T) {
	table := airline.Designators()
	var _ contract.Operators = table
	for name, want := range map[string]string{
		"United": "UAL", "UNITED": "UAL", "united airlines": "UAL",
		"Air China": "CCA", "airchina": "CCA", "air-china": "CCA",
		"Delta": "DAL", "Delta Air Lines": "DAL", "Speedbird": "BAW",
		"British Airways": "BAW", "Air New Zealand": "ANZ", "new zealand": "ANZ",
	} {
		assert.Contains(t, table.Operators(name), want, name)
	}
	for _, name := range []string{"", "foxtrabro", "puck trout bravo", "air"} {
		assert.Empty(t, table.Operators(name), name)
	}
	assert.Equal(t, []string{"CCA"}, contract.NamedOperators(table, "Air China"))
	assert.Nil(t, contract.NamedOperators(contract.TelephonyFunc(table.Telephony), "Air China"),
		"a table that cannot answer names nobody")
}
