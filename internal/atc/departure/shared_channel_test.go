package departure_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
)

// sharedWithApproach is a field publishing one radar channel, which routing
// binds Departure to beside Approach.
func sharedWithApproach() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if !strings.EqualFold(icao, "CYOW") {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: departureChannel},
			{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		}, nil
	})
}

type planOnFile struct{ plan contract.FlightPlan }

func (f *planOnFile) FlightPlan(context.Context, string) (contract.FlightPlan, bool, error) {
	return f.plan, true, nil
}

// Out of Seville on 30 November the check-in button said "for flight level
// three five zero", the level set in the altitude window, for an aircraft
// cleared to two four zero.
func TestTheCheckInButtonNamesTheClearedLevelNotTheAltitudeWindow(t *testing.T) {
	board := cleared("2766", 24000)
	board.strip.CruiseAltitudeFt = 35000
	h := working(t, departure.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Airspace: terminal(), Strips: board,
	})
	world := out(2, 45, 3500)
	selected := 35000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &selected}
	h.World(world)

	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)
	checkIn, ok := menu.Offered("check_in")
	require.True(t, ok, "%v", menu.Items)
	assert.Equal(t, "OTTAWA DEPARTURE, TEST123, passing 3500 feet for flight level 240", checkIn.Sentence)
}

// With no clearance on the board the window is all there is.
func TestTheCheckInButtonFallsBackToTheAltitudeWindow(t *testing.T) {
	h := ottawa(t, &contract.AbsentModel{})
	world := out(2, 45, 3500)
	selected := 7000.0
	world.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &selected}
	h.World(world)

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	checkIn, ok := menu.Offered("check_in")
	require.True(t, ok)
	assert.Equal(t, "OTTAWA DEPARTURE, TEST123, passing 3500 feet for 7000 feet", checkIn.Sentence)
}

// On a channel Approach works too, an arrival at this field is Approach's:
// Departure draws no "Check in" for the cockpit to confuse with Approach's.
func TestAnArrivalOnAChannelApproachSharesIsOfferedNothingHere(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Airspace: terminal(),
		Stations: sharedWithApproach(), Plans: &planOnFile{plan: contract.FlightPlan{Origin: "CYYZ", Destination: "CYOW"}},
	})
	h.World(out(25, 225, 11000))

	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)
	assert.Empty(t, menu.Items)
}

// The same arrival on a channel nobody shares is still offered the call.
func TestAnArrivalOnDeparturesOwnChannelIsStillOfferedACheckIn(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Airspace: terminal(),
		Plans: &planOnFile{plan: contract.FlightPlan{Origin: "CYYZ", Destination: "CYOW"}},
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel}}, nil
		}),
	})
	h.World(out(25, 225, 11000))

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	_, ok := menu.Offered("check_in")
	assert.True(t, ok)
}

// And this field's own departure keeps its check-in on the shared channel.
func TestADepartureOnAChannelApproachSharesIsStillOfferedACheckIn(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Airspace: terminal(),
		Stations: sharedWithApproach(), Strips: cleared("2766", 7000),
	})
	h.World(out(2, 45, 2500))

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	_, ok := menu.Offered("check_in")
	assert.True(t, ok)
}
