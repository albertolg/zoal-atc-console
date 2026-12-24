package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const torontoCentreChannel contract.FrequencyHz = 124025000

// nearTheBoundary is Ottawa's sky with the Toronto boundary drawn west of the
// field: Montreal Centre over the terminal area and east of the line, Toronto
// Centre west of it. AC21 left Ottawa westbound with that line three miles
// ahead.
func nearTheBoundary(torontoBeyondNM float64) contract.Airspace {
	montreal := terminal()
	return contract.AirspaceFunc(func(ctx context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		station, found, err := montreal.Controller(ctx, latitude, longitude, altitudeFt)
		if err != nil || !found || station.Role != contract.RoleCenter {
			return station, found, err
		}
		if longitude < cyow.LongitudeDeg &&
			milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, cyow.LatitudeDeg, longitude) > torontoBeyondNM {
			return contract.StationView{
				ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
				Role: contract.RoleCenter, FrequencyHz: torontoCentreChannel,
			}, true, nil
		}
		return station, true, nil
	})
}

func levelledAtTheTop(t *testing.T, sky contract.Airspace) *scenario.Harness {
	t.Helper()
	board := cleared("4776", 12000)
	board.strip.CruiseAltitudeFt = 36000
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: sky, Strips: board,
	})
	h.World(out(4, 270, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)
	require.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
	return h
}

// The live flight: at the top of the terminal area with Montreal overhead and
// Toronto a minute ahead. It goes to Toronto, not to Montreal for sixty seconds
// of "radar contact".
func TestAClimbOutOfTheTopIsHandedToTheCentreTheAircraftIsEntering(t *testing.T) {
	h := levelledAtTheTop(t, nearTheBoundary(15))

	h.World(out(12, 270, 11500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center one two four point zero two five")
	assert.Equal(t, string(contract.RoleCenter), departureState(t, h).HandedTo)
}

// Pointing away from the line, the centre overhead is the one it is staying in.
func TestAClimbAwayFromTheBoundaryStaysWithTheCentreOverhead(t *testing.T) {
	h := levelledAtTheTop(t, nearTheBoundary(15))

	h.World(out(12, 90, 11500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Montreal Center")
}

// Leaving the terminal area sideways asks the same question.
func TestLeavingTheTerminalAreaSidewaysIsHandedToTheCentreAhead(t *testing.T) {
	h := levelledAtTheTop(t, nearTheBoundary(28))

	h.World(out(26, 270, 10000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
}

// A boundary the aircraft would only clip — Toronto a minute on, Montreal again
// a minute after — is not a centre it is entering.
func TestASliceOfAnotherCentreIsNotWhereTheAircraftIsGoing(t *testing.T) {
	montreal := nearTheBoundary(15)
	sliver := contract.AirspaceFunc(func(ctx context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		station, found, err := montreal.Controller(ctx, latitude, longitude, altitudeFt)
		if station.ID == "CZYZ_CTR" &&
			milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, cyow.LatitudeDeg, longitude) > 17 {
			return terminal().Controller(ctx, latitude, cyow.LongitudeDeg+1, altitudeFt)
		}
		return station, found, err
	})
	h := levelledAtTheTop(t, sliver)

	h.World(out(12, 270, 11500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Montreal Center")
}

// A pilot handed on who calls again somewhere else is told where to go from
// there. Off Vancouver, Boundary Bay Departure sent ACA252 to Victoria Approach
// at 7,200 feet and, called again at 16,000 in the centre's sky, said "contact
// Victoria Intl Approach" a second time.
func TestAHandoffRepeatedLaterIsDecidedFromWhereTheAircraftIsNow(t *testing.T) {
	h := levelledAtTheTop(t, nearTheBoundary(15))
	h.World(out(12, 90, 11500))
	first, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "contact Montreal Center")

	h.World(out(30, 270, 20000))
	result, err := h.Pilot(context.Background(), "departure, two zero thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
}

// Still in the sky it was handed for, the handoff given is the one repeated.
func TestAHandoffRepeatedInTheSameSkyIsTheSameHandoff(t *testing.T) {
	h := levelledAtTheTop(t, nearTheBoundary(15))
	h.World(out(12, 90, 11500))
	first, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)

	h.World(out(14, 90, 12500))
	result, err := h.Pilot(context.Background(), "departure, one two thousand five hundred")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, first.Transmission.Text, result.Transmission.Text)
}
