package runtime

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestATransmissionNamesTheAircraftTheWayItIsSaid(t *testing.T) {
	published := contract.TelephonyFunc(func(designator string) (string, bool) {
		spoken, found := map[string]string{"DAL": "DELTA", "ACA": "AIR CANADA", "BAW": "SPEEDBIRD", "UAL": "UNITED",
			"XFL": "EX-FLIGHT", "CEA": "CORP-X", "BVN": "SHOW-ME"}[designator]
		return spoken, found
	})
	for callsign, text := range map[string]string{
		"DAL141": "Delta one forty-one, runway two three, cleared for takeoff.",
		// A telephony written with a hyphen is said as its words, and the
		// transmission splits them there too: XFL550 was refused 197 times.
		"XFL550":  "Ex-flight five fifty, radar contact.",
		"CEA12":   "Corp-x one two, roger.",
		"BVN7":    "Show-me seven, roger.",
		"DAL114":  "Delta one fourteen, contact Departure one two eight point eight.",
		"DAL100":  "Delta one hundred, roger.",
		"DAL1004": "Delta ten zero four, say again.",
		"ACA1200": "Air Canada twelve hundred, climb and maintain flight level three six zero.",
		"BAW9KM":  "Speedbird niner Kilo Mike, squawk four four three one.",
		"AC21":    "Alfa Charlie two one, readability five.",
		"N123XB":  "November one two three X-ray Bravo, radar contact.",
		// A digit after the comma is the instruction's, not the callsign's
		// (#1270): read through, it was UAL1941.
		"UAL1940": "United nineteen forty, one zero miles from LYNDI, cleared direct LYNDI.",
		"UAL1920": "United nineteen twenty, two thousand, maintain.",
		"DAL30":   "Delta thirty, niner miles from the field.",
	} {
		assert.True(t, names(text, callsign, published), callsign)
	}
}

// It still has to be this aircraft. A different flight number, another
// operator, or no callsign at all is a transmission that names nobody here.
func TestATransmissionNamingSomebodyElseDoesNotNameThisAircraft(t *testing.T) {
	published := contract.TelephonyFunc(func(designator string) (string, bool) {
		spoken, found := map[string]string{"DAL": "DELTA", "UAL": "UNITED"}[designator]
		return spoken, found
	})
	for callsign, text := range map[string]string{
		"DAL141": "Delta one forty, runway two three, cleared for takeoff.",
		"UAL141": "Delta one forty-one, roger.",
		"DAL114": "runway two three, cleared for takeoff.",
		// Nor does a callsign run on over a comma into the digits after it.
		"UAL1941": "United nineteen forty, one zero miles from LYNDI.",
		"DAL1410": "Delta one forty-one, zero.",
	} {
		assert.False(t, names(text, callsign, published), callsign+": "+text)
	}
}

// A broadcast names nobody and passes, while it instructs nobody (#1237). One
// that asks for a readback or carries an instruction is refused: that is a
// clearance with no aircraft in front of it.
func TestABroadcastNamesNobodyAndInstructsNobody(t *testing.T) {
	input := contract.Input{Flight: contract.FlightView{Callsign: "AC21"}}
	broadcast := func(edit func(*contract.Transmission)) contract.Outcome {
		said := &contract.Transmission{ID: "x", Role: contract.RoleTower, Category: contract.CategoryBroadcast,
			Text: "attention all aircraft, runway change, runway zero seven now in use."}
		edit(said)
		return contract.Outcome{Transmission: said}
	}
	assert.NoError(t, addressed(input, broadcast(func(*contract.Transmission) {}), nil))
	assert.Error(t, addressed(input, broadcast(func(t *contract.Transmission) { t.RequiresReadback = true }), nil))
	assert.Error(t, addressed(input, broadcast(func(t *contract.Transmission) {
		t.Elements = []contract.Element{{Kind: "altitude"}}
	}), nil))
	advisory := broadcast(func(t *contract.Transmission) { t.Category = contract.CategoryAdvisory })
	assert.Error(t, addressed(input, advisory, nil), "anything else still names its aircraft")
}

// Every operator in the published table is recognised in front of its flight
// number, the way every role says it: a check that cannot read a callsign the
// roles were given to say refuses the transmission, and refused, it restarted
// the position (XFL550, "Ex-flight five fifty").
func TestEveryPublishedTelephonyNamesItsAircraft(t *testing.T) {
	table := airline.Designators()
	scanner := bufio.NewScanner(strings.NewReader(telephonyTable(t)))
	for scanner.Scan() {
		designator, _, _ := strings.Cut(scanner.Text(), "\t")
		if _, published := table.Telephony(designator); !published {
			continue
		}
		callsign := designator + "552"
		text := contract.RadioCallsign(table, callsign) + ", radar contact."
		assert.True(t, names(text, callsign, table), text)
	}
}

func telephonyTable(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../airline/telephony.tsv")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
