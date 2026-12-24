package routing

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A brace in a quoted value is text, not the end of the answer or the start of
// another. Read as either, the model's choice of position was lost and the
// first published one answered instead.
func TestABraceInAQuotedValueDoesNotLoseTheSector(t *testing.T) {
	candidates := []contract.StationView{
		{ID: "CYYZ_S_GND", FrequencyHz: 121_900_000},
		{ID: "CYYZ_N_GND", FrequencyHz: 121_650_000},
	}
	for name, reply := range map[string]string{
		"closing brace": `{"reason": "north side }", "frequency_hz": 121650000, "confidence": 0.9}`,
		"opening brace": `{"reason": "north { side", "frequency_hz": 121650000, "confidence": 0.9}`,
		"reasoned first": `Perhaps {"frequency_hz": 121900000, "confidence": 0.8}. No: ` +
			`{"frequency_hz": 121650000, "confidence": 0.9}`,
	} {
		t.Run(name, func(t *testing.T) {
			station, chosen, err := readSector(reply, candidates)
			require.NoError(t, err)
			require.True(t, chosen)
			assert.Equal(t, "CYYZ_N_GND", station.ID)
		})
	}
}

// Anything short of one of the published frequencies, said with confidence, is
// no answer: the caller names the channel it would have named anyway.
func TestAReplyThatNamesNoPositionIsNoAnswer(t *testing.T) {
	candidates := []contract.StationView{{ID: "CYYZ_S_GND", FrequencyHz: 121_900_000}, {ID: "CYYZ_N_GND", FrequencyHz: 121_650_000}}
	for name, reply := range map[string]string{
		"prose":                "Ground South works that aircraft.",
		"nothing":              "",
		"another shape":        `{"frequency_hz": 121900000, "confidence": "high"}`,
		"no frequency":         `{"confidence": 0.9}`,
		"a null frequency":     `{"frequency_hz": null, "confidence": 0.9}`,
		"a name":               `{"frequency_hz": "Ground South", "confidence": 0.9}`,
		"a negative frequency": `{"frequency_hz": -121900000, "confidence": 0.9}`,
		"an absurd frequency":  `{"frequency_hz": 1e300, "confidence": 0.9}`,
		"another field's":      `{"frequency_hz": 118700000, "confidence": 0.9}`,
		"just under the gate":  `{"frequency_hz": 121900000, "confidence": 0.69}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, chosen, err := readSector(reply, candidates)
			require.NoError(t, err)
			assert.False(t, chosen)
		})
	}
	station, chosen, err := readSector(`{"frequency_hz": 1.219e+08, "confidence": 0.7}`, candidates)
	require.NoError(t, err)
	require.True(t, chosen, "one number written another way, at the gate")
	assert.Equal(t, "CYYZ_S_GND", station.ID)
}
