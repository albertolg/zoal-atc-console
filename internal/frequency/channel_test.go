package frequency_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

func TestWireMHzConvertsOnceToCanonicalIntegerHz(t *testing.T) {
	channel, err := frequency.FromMHz(121.9)
	require.NoError(t, err)
	assert.Equal(t, uint64(121900000), uint64(channel))
	assert.Equal(t, 121.9, frequency.MHz(channel))
}

// A radio's MHz is a binary fraction that is never quite the channel, so it is
// rounded to the hertz: an 8.33 kHz channel is compared for equality later.
func TestAChannelIsExactWhateverTheFloatWas(t *testing.T) {
	for mhz, want := range map[float64]uint64{
		118.005: 118_005_000, 132.055: 132_055_000, 136.975: 136_975_000, 121.89999999: 121_900_000,
		5.598: 5_598_000, 0: 0,
	} {
		channel, err := frequency.FromMHz(mhz)
		require.NoError(t, err)
		assert.Equal(t, want, uint64(channel), "%v MHz", mhz)
	}
}

func TestAFrequencyThatIsNoFrequencyIsRefused(t *testing.T) {
	for _, mhz := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -121.9, 1e300} {
		channel, err := frequency.FromMHz(mhz)
		assert.Error(t, err, "%v MHz", mhz)
		assert.Zero(t, channel, "%v MHz", mhz)
	}
}
