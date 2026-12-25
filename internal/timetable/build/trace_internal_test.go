package build

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A transponder nobody has set sends all zeros. A Boeing 737 out of Los Angeles
// was in the timetable, and on the radio, as 00000000.
func TestAnUnsetCallsignIsNone(t *testing.T) {
	for said, want := range map[string]string{"00000000": "", "@@@@@@@@": "", "SWA100  ": "SWA100", "N0": "N0"} {
		var s sample
		require.NoError(t, json.Unmarshal([]byte(`[10,33.9,-118.4,5000,250,90,0,1200,{"flight":"`+said+`"}]`), &s))
		assert.Equal(t, want, s.callsign, said)
	}
}
