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

// withDepartureSeat is Ottawa publishing one radar channel, which routing binds
// Departure to beside Approach.
func withDepartureSeat() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if !strings.EqualFold(icao, "CYOW") {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: approachChannel},
			{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: approachChannel},
		}, nil
	})
}

func departedHere(destination string) *stripBoard {
	return &stripBoard{strip: contract.Strip{
		FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true,
		DestinationICAO: destination, AltitudeFt: 24000, CruiseAltitudeFt: 35000,
	}}
}

// Out of Seville on 30 November the tower handed MML101 to Departure, and the
// cockpit's "Check in" was Approach's: both roles offered one on the channel
// they share, and the button went to whichever menu had arrived last.
// Approach offers this field's own departures nothing to press.
func TestADepartureOffThisFieldIsOfferedNothingWhereDepartureSharesTheChannel(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: withDepartureSeat(),
		Weather: vfr(), Strips: departedHere("CYYZ"),
	})
	h.World(out(1, 270, 2000))

	menu, offered, err := h.Menu(context.Background())
	require.NoError(t, err)
	require.True(t, offered)
	assert.Empty(t, menu.Items)
}

// Where Approach works its channel alone it is the departure controller too,
// and the departure checks in with it.
func TestADepartureOffThisFieldChecksInWhereApproachIsAlone(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: departedHere("CYYZ"),
	})
	h.World(out(1, 270, 2000))

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	_, ok := menu.Offered("check_in")
	assert.True(t, ok)
}

// A flight that left here and is coming back is an arrival again.
func TestAFlightReturningHereIsStillOfferedACheckIn(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: withDepartureSeat(),
		Weather: vfr(), Strips: departedHere("CYOW"),
	})
	h.World(out(15, 45, 8000))

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	_, ok := menu.Offered("check_in")
	assert.True(t, ok)
}

// ceilingAt is Ottawa's terminal area to the given altitude and Montreal
// Centre above it and beyond twenty miles.
func ceilingAt(topFt float64) (contract.Airspace, contract.Jurisdictions) {
	own := contract.StationView{
		ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA TERMINAL",
		Role: contract.RoleApproach, FrequencyHz: approachChannel,
	}
	centre := contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
	covering := func(latitude, longitude, altitude float64) []contract.StationView {
		if distanceFromField(latitude, longitude) <= 20 && altitude <= topFt {
			return []contract.StationView{own, centre}
		}
		return []contract.StationView{centre}
	}
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitude float64) (contract.StationView, bool, error) {
			return covering(latitude, longitude, altitude)[0], true, nil
		}), contract.JurisdictionsFunc(func(_ context.Context, latitude, longitude, altitude float64) ([]contract.StationView, error) {
			return covering(latitude, longitude, altitude), nil
		})
}

// MML101 levelled at flight level two four zero, a hundred feet under the top
// of the Seville TMA, filed for three five zero. Approach, working it as
// passing through, gives a transit no climb and looked at the level above
// only when it had assigned one: the aircraft sat there until the pilot left
// the frequency on their own. An aircraft that wants higher than this sky is
// the next controller's to climb.
func TestATransitLevelUnderTheCeilingAndWantingHigherIsHandedOn(t *testing.T) {
	airspace, jurisdictions := ceilingAt(24500)
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYYZ"), Airspace: airspace, Jurisdictions: jurisdictions,
	})
	h.World(out(5, 45, 8000))
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.Equal(t, "CYOW", approachState(t, h).Transit)

	level := out(8, 225, 24000)
	level.Ownship.HeadingDeg = 45 // toward the field: nowhere near the side
	level.Ownship.GroundspeedKts = 100
	selected := 35000.0
	level.Ownship.Cockpit = &contract.Cockpit{SelectedAltitudeFt: &selected}
	result, err := h.World(level).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Equal(t, "TEST123, contact Montreal Center one three two point four five.", result.Transmission.Text)
}

// One that has all the height it wants stays where it is.
func TestATransitAtItsLevelUnderTheCeilingStays(t *testing.T) {
	airspace, jurisdictions := ceilingAt(24500)
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYYZ"), Airspace: airspace, Jurisdictions: jurisdictions,
	})
	h.World(out(5, 45, 8000))
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)

	level := out(8, 225, 18000)
	level.Ownship.HeadingDeg = 45
	level.Ownship.GroundspeedKts = 100
	result, err := h.World(level).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, approachState(t, h).HandedTo)
}

type planOnFile struct{ plan contract.FlightPlan }

func (f *planOnFile) FlightPlan(context.Context, string) (contract.FlightPlan, bool, error) {
	return f.plan, true, nil
}

// A departure with no clearance on the board is known by the plan it filed.
func TestADepartureKnownOnlyByItsPlanIsOfferedNothingWhereDepartureSharesTheChannel(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Airports: airports(), Stations: withDepartureSeat(),
		Weather: vfr(), Plans: &planOnFile{plan: contract.FlightPlan{Origin: "CYOW", Destination: "CYYZ"}},
	})
	h.World(out(1, 270, 2000))

	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	assert.Empty(t, menu.Items)
}
