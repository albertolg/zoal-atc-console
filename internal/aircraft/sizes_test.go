package aircraft_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
)

// The stand an aircraft fits is decided by its wingspan, and the code letters
// come out where the published types put them.
func TestTypesFallInTheirPublishedCodeLetters(t *testing.T) {
	sizes := aircraft.FAACharacteristics()
	require.Contains(t, sizes.Version, "sha256")
	for designator, letter := range map[string]string{
		"C172": "A", "DH8D": "C", "A319": "C", "B738": "C", "E195": "C",
		"A339": "E", "B77W": "E", "A388": "F",
	} {
		size, found := sizes.AircraftSize(context.Background(), designator)
		require.True(t, found, designator)
		assert.Equal(t, letter, size.CodeLetter(), designator)
	}
	_, found := sizes.AircraftSize(context.Background(), "ZZZZ")
	assert.False(t, found, "a type the FAA does not publish has no size")
}
