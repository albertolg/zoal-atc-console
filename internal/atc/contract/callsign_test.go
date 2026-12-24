package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestACallsignIsSaidTheWayItIsSaidOnTheRadio(t *testing.T) {
	published := contract.TelephonyFunc(func(designator string) (string, bool) {
		spoken, found := map[string]string{
			"DAL": "DELTA", "ACA": "AIR CANADA", "UAL": "UNITED", "AAL": "AMERICAN", "BAW": "SPEEDBIRD",
		}[designator]
		return spoken, found
	})
	for written, want := range map[string]string{
		// FAA JO 7110.65 2-4-20's own examples, and the flights that asked.
		"AAL52":   "American fifty-two",
		"DAL100":  "Delta one hundred",
		"UAL101":  "United one zero one",
		"DAL010":  "Delta zero one zero",
		"DAL2020": "Delta twenty twenty",
		"DAL1004": "Delta ten zero four",
		"DAL141":  "Delta one forty-one",
		"DAL114":  "Delta one fourteen",
		"ACA1200": "Air Canada twelve hundred",
		"BAW9":    "Speedbird niner",
		"BAW9KM":  "Speedbird niner Kilo Mike",
		// Not a designator, or not one with telephony: spelled.
		"AC21":   "Alfa Charlie two one",
		"N123AB": "November one two three Alfa Bravo",
	} {
		assert.Equal(t, want, contract.RadioCallsign(published, written), written)
	}
	assert.Equal(t, "DAL141", contract.RadioCallsign(nil, "DAL141"), "no table, nothing to say it from")
}

func TestOnlyTheAddressIsSaidDifferently(t *testing.T) {
	published := contract.TelephonyFunc(func(designator string) (string, bool) {
		return "DELTA", designator == "DAL"
	})
	input := contract.Input{Flight: contract.FlightView{Callsign: "DAL141"}}
	said := contract.OnTheRadio(published, input, contract.Outcome{Transmission: &contract.Transmission{
		Text: "DAL141, follow DAL141 traffic.",
	}})
	assert.Equal(t, "Delta one forty-one, follow DAL141 traffic.", said.Transmission.Text)

	untouched := contract.OnTheRadio(published, input, contract.Outcome{})
	assert.Nil(t, untouched.Transmission)
}

// Four digits are two groups, and a group that begins with a zero is said
// "zero" and then the digit: twelve zero four, not twelve and then four.
func TestAFourDigitNumberIsTwoGroupsEvenWhenTheSecondBeginsWithZero(t *testing.T) {
	published := contract.TelephonyFunc(func(string) (string, bool) { return "DELTA", true })
	assert.Equal(t, "Delta twelve zero four", contract.RadioCallsign(published, "DAL1204"))

	// A flight number is only said where there is one.
	assert.Empty(t, contract.FlightNumberInGroups(""))
}
