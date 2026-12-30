package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// skywest5082 is SKW5082 at a simulated Denver with its taxi to Gate A64E, and the places it
// passed at minutes 80.3 and 80.6.
func skywest5082(t *testing.T) (h *scenario.Harness, rolling, stands func(...contract.Track) contract.WorldView) {
	t.Helper()
	inUse := "34L"
	h = denverFor(t, "SKW5082", "Gate A64E", &inUse, newAuthority())
	taxi := issuedTaxi(t, h, standing(39.849046, -104.66164, 301))
	require.Equal(t, "Gate A64E", taxi.Destination)
	heard(t, h, taxi.ID)
	rolling = func(tracks ...contract.Track) contract.WorldView {
		view := standing(39.852803, -104.666959, 332, tracks...)
		view.Ownship.GroundspeedKts = 8
		return view
	}
	return h, rolling, func(tracks ...contract.Track) contract.WorldView {
		return standing(39.853274, -104.666997, 350, tracks...)
	}
}

// SKW5082 was told to hold for SKW4710, parked on the next stand, and stopped 35 metres short
// of its own. Ground counted it as parked there and took its taxi, so "continue taxi" was never
// said. It stood in the lane for 100 minutes, with three behind it.
func TestAnAircraftIsNotHeldForOneParkedOnAnotherStand(t *testing.T) {
	h, rolling, _ := skywest5082(t)
	out := tick(t, h, rolling(stopped("SKW4710", 39.853526, -104.666694, scenarioNow)))
	assert.Nil(t, out.Transmission, "SKW4710 is in nobody's way")
	assert.Empty(t, groundState(t, h).SpacingHeld)
}

func TestAnAircraftHeldShortOfItsStandKeepsItsTaxi(t *testing.T) {
	h, rolling, stands := skywest5082(t)
	// Pushed back from the same stand, and in the lane.
	pushed := func() contract.Track { return stopped("SKW4710", 39.85353, -104.66700, scenarioNow) }
	out := tick(t, h, rolling(pushed()))
	require.NotNil(t, out.Transmission)
	require.Equal(t, "SKW5082, hold position, B738 ahead.", out.Transmission.Text)
	heard(t, h, out.Transmission.ID)

	tick(t, h, stands(pushed()))
	require.NotNil(t, groundState(t, h).Taxi, "held short of its stand, it has not arrived")

	var said string
	for range 10 {
		h.Advance(2 * time.Second)
		if out := tick(t, h, stands()); out.Transmission != nil {
			said = out.Transmission.Text
			break
		}
	}
	assert.Equal(t, "SKW5082, continue taxi.", said, "SKW4710 has gone")
}

// Every aircraft that parked with a hold open stood on its stand, and its taxi ends there.
func TestAnAircraftOnItsStandHasArrivedThoughHeld(t *testing.T) {
	h, rolling, _ := skywest5082(t)
	out := tick(t, h, rolling(stopped("SKW4710", 39.85353, -104.66700, scenarioNow)))
	require.NotNil(t, out.Transmission)
	heard(t, h, out.Transmission.ID)
	tick(t, h, standing(39.853227, -104.667398, 180, stopped("SKW4710", 39.85353, -104.66700, scenarioNow)))
	assert.Nil(t, groundState(t, h).Taxi)
}
