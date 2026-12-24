package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// reportingAltimeter is the identification with the field reporting an altimeter, at
// a field in the country given.
func reportingAltimeter(t *testing.T, country string, observation *contract.Observation, world contract.WorldView) (*scenario.Harness, *contract.Transmission) {
	t.Helper()
	field := cyow
	field.Country = country
	field.Procedures = []contract.Procedure{ils08R}
	observation.Station, observation.ObservedAt = "CYOW", observedAt
	observation.VisibilityMeters = 10000
	observation.Clouds = []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 4500}}
	weather := contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
		return *observation, strings.EqualFold(station, "CYOW"), nil
	})
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Stations: stations(), Weather: weather,
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	})
	h.World(world)
	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission
}

// Into Kennedy BSC16 was descended from 16,600 feet, vectored and cleared for
// the ILS without an altimeter (A62). Under the FAA it goes on initial contact
// (FAA JO 7110.65 2-7-1, 4-7-10), as information: what is read back is the
// descent.
func TestTheAltimeterGoesWithTheIdentification(t *testing.T) {
	h, said := reportingAltimeter(t, "USA United States",
		&contract.Observation{AltimeterInHg: 30.12, AltimeterUnit: contract.PressureInHg},
		relativeTo(40, 6, 99, 11000))

	assert.Contains(t, said.Text, "radar contact, four zero miles west of Ottawa, altimeter three zero one two.")
	assert.Contains(t, said.Text, "Descend and maintain three thousand.")
	state := approachState(t, h)
	assert.True(t, state.AltimeterGiven)
	assert.NotContains(t, state.Assigned.Phrase.Text, "altimeter", "an altimeter is not read back under the FAA")
}

// Under ICAO the QNH goes with the first clearance to an altitude, and is
// read back (Doc 4444 4.5.7.5.1).
func TestTheQNHGoesWithTheDescentToAnAltitude(t *testing.T) {
	h, said := reportingAltimeter(t, "DEU Germany",
		&contract.Observation{AltimeterHPa: 1013, AltimeterUnit: contract.PressureHPa},
		relativeTo(40, 6, 99, 11000))

	assert.Contains(t, said.Text, "QNH one zero one three")
	assert.NotContains(t, said.Text, "identified, four zero miles west of Ottawa, QNH")
	state := approachState(t, h)
	assert.True(t, state.AltimeterGiven)
	assert.Contains(t, state.Assigned.Phrase.Text, "QNH one zero one three", "a QNH is read back")
}

// An arrival identified with no altimeter to give gets it on its own once
// the field reports one, and only once.
func TestTheAltimeterIsGivenOnceThereIsOne(t *testing.T) {
	observation := &contract.Observation{}
	h, said := reportingAltimeter(t, "USA United States", observation, relativeTo(40, 6, 99, 11000))
	require.NotContains(t, said.Text, "altimeter")
	require.False(t, approachState(t, h).AltimeterGiven)

	// Said on a tick with nothing more pressing, and once.
	observation.AltimeterInHg, observation.AltimeterUnit = 29.92, contract.PressureInHg
	given := 0
	for miles := 36.0; miles > 24; miles -= 3 {
		h.Advance(flown)
		result, err := h.World(relativeTo(miles, 6, 99, 3000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil && strings.Contains(result.Transmission.Text, "altimeter") {
			assert.Equal(t, "TEST123, altimeter two niner niner two.", result.Transmission.Text)
			given++
		}
	}
	assert.Equal(t, 1, given)
	assert.True(t, approachState(t, h).AltimeterGiven)
}
