package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// checkingIn is an arrival calling this position twenty miles out, at a field
// landing 07, in the country and weather given.
func checkingIn(t *testing.T, country string, weather contract.Weather) string {
	t.Helper()
	field := cyow
	field.Country = country
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Stations: stations(), Weather: weather,
		Field: contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "07"}, strings.EqualFold(icao, "CYOW"), nil
		}),
	})
	h.World(out(20, 45, 8000))
	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission.Text
}

// A US field in visual conditions runs arrivals onto the visual approach
// (FAA JO 7110.65 7-4-2): briefed with the identification, and cleared when
// the pilot reports the airport in sight.
func TestAUSFieldInVisualConditionsExpectsTheVisual(t *testing.T) {
	said := checkingIn(t, "USA United States", vfr())
	assert.Contains(t, said, "Expect visual approach runway zero seven")
	assert.Contains(t, said, "in sight")
	assert.NotContains(t, said, "ILS")
}

// Below visual conditions it is the instrument approach.
func TestAUSFieldBelowVisualConditionsExpectsTheILS(t *testing.T) {
	said := checkingIn(t, "USA United States", marginal())
	assert.Contains(t, said, "Expect ILS runway zero seven")
	assert.NotContains(t, said, "visual")
}

// Outside the United States a visual is asked for rather than expected.
func TestAFieldOutsideTheUSStillExpectsTheILS(t *testing.T) {
	said := checkingIn(t, "CAN Canada", vfr())
	assert.Contains(t, said, "Expect ILS runway zero seven")
}
