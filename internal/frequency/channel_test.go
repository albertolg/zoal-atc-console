package frequency_test

import (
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
