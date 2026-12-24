package delivery

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A callsign the console says is one it must be able to hear back. The radio
// form spells A as "Alfa", as ICAO does, and this table knew only "alpha".
func TestEveryLetterOfACallsignAsSaidIsReadBackAsItself(t *testing.T) {
	lufthansa := contract.TelephonyFunc(func(designator string) (string, bool) {
		return "LUFTHANSA", designator == "DLH"
	})
	for letter := 'A'; letter <= 'Z'; letter++ {
		written := "DLH2" + string(letter) + "M"
		said := contract.RadioCallsign(lufthansa, written)
		assert.Equal(t, written, contract.ReduceCallsign(contract.CallsignAsWritten(lufthansa, said, written)), said)
	}
}
