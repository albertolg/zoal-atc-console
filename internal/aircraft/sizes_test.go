package aircraft_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
)

// The code letters, which a wingspan decides, come out where the published
// types put them.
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

// The wheelbase is published for every type, and is what puts an aircraft back
// from the place its nose gear stands on.
func TestTypesCarryTheirPublishedWheelbase(t *testing.T) {
	sizes := aircraft.FAACharacteristics()
	for designator, feet := range map[string]float64{"C172": 5.4, "A320": 41.5, "B738": 51.2, "B77W": 102.4} {
		size, found := sizes.AircraftSize(context.Background(), designator)
		require.True(t, found, designator)
		assert.InDelta(t, feet, size.WheelbaseFt, 0.01, designator)
		assert.InDelta(t, feet*0.3048*0.9, size.NoseGearAheadMeters(), 0.01, designator)
	}
}
