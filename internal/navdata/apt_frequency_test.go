package navdata

import (
	"strconv"
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Every channel written in kilohertz is read as exactly that channel. Divided
// by a thousand and multiplied by a million in floating point, 133200 was
// 133199999 Hz, and the cockpit matched no menu to its 133.200.
func TestParseFrequencyIsExactForEveryChannel(t *testing.T) {
	for khz := 118000; khz <= 137000; khz += 5 {
		raw := []string{"1055", strconv.Itoa(khz), "CLR"}
		got, ok := parseFrequency(raw, "1055", 1000)
		if !ok {
			t.Fatalf("%d: not parsed", khz)
		}
		if want := contract.FrequencyHz(khz) * 1000; got.Hz != want {
			t.Fatalf("%d kHz read as %d Hz, want %d", khz, got.Hz, want)
		}
	}
}
