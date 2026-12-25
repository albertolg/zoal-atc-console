package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A stand is sized by the wingspan it can take, on the ICAO code letter scale
// (Annex 14 Vol I, Table 1-1). The table is in metres and published wingspans
// are in feet, so the boundaries also check the conversion.
func TestAWingspanIsReadAsTheCodeLetterItFallsIn(t *testing.T) {
	for _, test := range []struct {
		name       string
		wingspanFt float64
		want       string
	}{
		// Real types, at the wingspan they are published with. The two 747s sit
		// either side of the E/F bound.
		{"a Cessna 172", 36.1, "A"},
		{"a Cessna Citation CJ3", 53.3, "B"},
		{"a Boeing 737-800", 117.5, "C"},
		{"a Boeing 747-400", 211.4, "E"},
		{"a Boeing 747-8", 224.3, "F"},
		{"an Airbus A380", 261.6, "F"},

		// Either side of each letter's lower bound, which is in metres.
		{"just under fifteen metres", 49.0, "A"},
		{"at fifteen metres", 49.3, "B"},
		{"just under twenty-four metres", 78.5, "B"},
		{"at twenty-four metres", 79.0, "C"},
		{"just under thirty-six metres", 118.0, "C"},
		{"at thirty-six metres", 118.5, "D"},
		{"just under fifty-two metres", 170.0, "D"},
		{"at fifty-two metres", 171.0, "E"},
		{"just under sixty-five metres", 213.0, "E"},
		{"at sixty-five metres", 214.0, "F"},
		{"just under eighty metres", 262.0, "F"},

		// Nothing where the wingspan is not known, and nothing for a type wider
		// than any airport is built for: there is no code letter above F.
		{"no wingspan published", 0, ""},
		{"a wingspan that is not a number of feet", -1, ""},
		{"wider than any code letter", 290, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, contract.CodeLetterForWingspan(test.wingspanFt))

			// The type reads its own published wingspan rather than repeating
			// the table.
			size := &contract.AircraftSize{WingspanFt: test.wingspanFt, Engine: "jet"}
			assert.Equal(t, test.want, size.CodeLetter())
		})
	}
}
