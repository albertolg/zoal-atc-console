package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Any callsign the console says must be one it can hear back, including the
// ICAO spelling "Alfa".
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
