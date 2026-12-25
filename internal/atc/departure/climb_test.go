package departure_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A departure checking in has a level on its strip, and this position confirms
// it with the identification: "radar contact, climb and maintain five
// thousand".
func TestCheckingInIsAnsweredWithRadarContactAndTheLevelOnTheBoard(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 5000), out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "climb and maintain five thousand",
		"the level is on the board and the pilot has not heard it from a radar position")

	state := departureState(t, h)
	require.NotNil(t, state.Climb, "and it is this position's assignment now")
	assert.Equal(t, 5000, state.Climb.AltitudeFt)
}

// With no level on the strip, none is invented.
func TestCheckingInWithNoLevelOnTheBoardIsJustRadarContact(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 0), out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}

// A climb-via clearance carries a cruise level rather than an assignment. The
// initial climb belongs to the procedure, so no level is given here.
func TestAClimbViaClearanceGetsNoLevelFromThisPosition(t *testing.T) {
	board := cleared("4776", 23000)
	board.strip.ClimbVia = true

	h, said := checkingIn(t, board, out(4, 45, 2500))
	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}

// A level in somebody else's airspace is not confirmed here. The aircraft is
// climbed to the top of this position's airspace, and the next controller gives
// the rest.
func TestALevelBeyondThisAirspaceBecomesTheTopOfThisOne(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 35000), out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "climb and maintain one two thousand",
		"as high as this terminal area goes, and not the flight level on the strip")

	state := departureState(t, h)
	require.NotNil(t, state.Climb)
	assert.Equal(t, 12000, state.Climb.AltitudeFt)
}

// The ceiling is never above what the aircraft is already cleared to.
func TestTheCeilingNeverExceedsTheClearance(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 8000), out(4, 45, 2500))

	assert.Contains(t, said, "climb and maintain eight thousand")
	assert.Equal(t, 8000, departureState(t, h).Climb.AltitudeFt)
}

// An aircraft that checks in already above this airspace has no climb to be
// given here. It is identified, and the handoff comes next.
func TestNoCeilingAboveAnAircraftThatIsAlreadyOutOfThisAirspace(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 35000), squawking(out(40, 45, 14000), 4776))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}

// With no published boundary there is no basis to refuse the strip's level, so
// it is given whole.
func TestWithNoAirspaceAtAllTheStripsLevelIsGivenWhole(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(),
		"Ottawa departure, test one two three, two thousand climbing")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level three five zero")
}

// The level is an instruction, so it has to be read back.
func TestTheInitialClimbHasToBeReadBack(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: terminal(), Strips: cleared("4776", 5000),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(),
		"Ottawa departure, test one two three, two thousand climbing five thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback)
	require.Len(t, result.Timers, 1)
	assert.Equal(t, "departure.readback_overdue", result.Timers[0].Kind)
}

// At check-in the smallest volume over the aircraft is the tower's control
// zone: here it is at 2,500 feet, four miles out, inside a zone to 3,000. The
// climb is decided by who owns the requested level, not by the volume the
// aircraft is in while it asks.
func TestAClimbIsNotRefusedForBeingAskedFromInsideTheControlZone(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain eight thousand.", result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "Ottawa Terminal",
		"a controller does not tell a pilot to expect higher from itself")

	state := departureState(t, h)
	require.NotNil(t, state.Climb)
	assert.Equal(t, 8000, state.Climb.AltitudeFt)
}

// A TRACON is one volume worked by two positions, and atc.dat types it as
// approach control. A boundary published under the other role at the same
// facility is not a refusal.
func TestTheOtherHalfOfTheTerminalAreaIsNotSomebodyElse(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "12000"},
	})
	h.World(out(12, 45, 6000))

	result, err := h.Pilot(context.Background(), "request one two thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain one two thousand.", result.Transmission.Text)
}

// Above the terminal area the level is the centre's, so this position gives as
// much as it owns and says who gives the rest.
func TestALevelAboveTheTerminalAreaIsStillTheCentresToGive(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "16000"},
	})
	h.World(out(12, 45, 6000))

	result, err := h.Pilot(context.Background(), "request one six thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain one two thousand, expect higher from Montreal Center.",
		result.Transmission.Text)
	require.NotNil(t, departureState(t, h).Climb)
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt,
		"the centre's sixteen thousand is not this position's to give")
}

// An aircraft already holding the top of this airspace has nothing more to be
// given here, so the request is refused.
func TestALevelAboveTheTerminalAreaIsRefusedAtTheTopOfIt(t *testing.T) {
	h := identified(t,
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "12000"}},
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "23000"}},
	)
	h.World(out(12, 45, 6000))
	_, err := h.Pilot(context.Background(), "request one two thousand")
	require.NoError(t, err)
	require.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)

	h.World(out(14, 45, 9000))
	result, err := h.Pilot(context.Background(), "request flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable higher, expect higher from Montreal Center.",
		result.Transmission.Text)
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
}

// A climb-via-SID strip gives no level at check-in. A request for a flight
// level is then answered with the climb this position can give, and at the top
// of it the aircraft is handed on with the centre's frequency.
func TestAClimbViaSIDDepartureAskingForTheFlightLevelsIsClimbedAndHandedOn(t *testing.T) {
	board := cleared("4776", 35000)
	board.strip.ClimbVia = true
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"}},
	}}
	h := working(t, departure.Dependencies{
		Model: model, Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(squawking(out(4, 45, 2500), 4776))
	checkIn, err := h.Pilot(context.Background(), "departure, two thousand climbing via the SID")
	require.NoError(t, err)
	require.NotNil(t, checkIn.Transmission)
	require.Nil(t, departureState(t, h).Climb, "climb via SID: check-in has no level to confirm")

	h.World(squawking(out(10, 45, 7000), 4776))
	result, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain one two thousand, expect higher from Montreal Center.",
		result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	require.NotNil(t, departureState(t, h).Climb)
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)

	// Levelled at the top of the terminal area: handed on, with a frequency.
	h.World(squawking(out(16, 45, 12000), 4776))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission, "nobody handed the aircraft on at the top")
	assert.Contains(t, handed.Transmission.Text, "contact Montreal")
	assert.Equal(t, "center", departureState(t, h).HandedTo)
}

// neighbouringTRACON is Ottawa's sky with the terminal volume filed under CYND.
// One TRACON may serve several fields while the boundary file names only one of
// them.
func neighbouringTRACON() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
		miles := milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, latitude, longitude)
		if miles <= 7 && altitudeFt <= 3000 {
			return contract.StationView{
				ID: "CYOW_TWR", Facility: "CYOW", Name: "OTTAWA",
				Role: contract.RoleTower, FrequencyHz: towerChannel,
			}, true, nil
		}
		if miles <= 25 && altitudeFt <= 12500 {
			return contract.StationView{
				ID: "CYND_APP", Facility: "CYND", Name: "Ottawa/Gatineau",
				Role: contract.RoleApproach, FrequencyHz: 127700000,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
}

// ottawasOwn is Ottawa's own terminal airspace: the same column the
// neighbouring field's record covers, filed under CYOW as well.
func ottawasOwn() contract.TerminalAreas {
	return contract.TerminalAreasFunc(func(_ context.Context, airport string, latitude, longitude, altitudeFt float64) (bool, error) {
		return airport == "CYOW" && milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, latitude, longitude) <= 25 &&
			altitudeFt <= 12500, nil
	})
}

// noneOfOttawas is a field whose own terminal airspace is nowhere near.
func noneOfOttawas() contract.TerminalAreas {
	return contract.TerminalAreasFunc(func(context.Context, string, float64, float64, float64) (bool, error) {
		return false, nil
	})
}

// checksInUnderANeighbour is a departure checking in under a volume filed to
// another airport, and what it is told, given this field's own terminal areas.
func checksInUnderANeighbour(t *testing.T, terminal contract.TerminalAreas) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: neighbouringTRACON(), Terminal: terminal,
		Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(),
		"Ottawa departure, test one two three, two thousand climbing")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result
}

// A terminal area may be filed under two fields, with the other field's copy
// the smallest owner. The sky is still this position's, because this airport's
// own terminal airspace contains it.
func TestThisFieldsOwnTerminalAreaIsThisPositionsSkyWhoeverElseFilesIt(t *testing.T) {
	h, result := checksInUnderANeighbour(t, ottawasOwn())

	assert.Contains(t, result.Transmission.Text, "climb and maintain one two thousand",
		"this airport's terminal area, whoever else's record covers it")
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
}

// Another airport's approach is another controller, although the role is one
// this position shares a terminal area with.
func TestAnotherAirportsTerminalAreaIsNotThisPositionsSky(t *testing.T) {
	h, result := checksInUnderANeighbour(t, noneOfOttawas())
	assert.NotContains(t, result.Transmission.Text, "climb and maintain one two thousand",
		"not this position's to give")

	handed, err := h.World(out(8, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	assert.Contains(t, handed.Transmission.Text, "contact")
	assert.Equal(t, "approach", departureState(t, h).HandedTo)
}

// The tower below and the centre above are never this position's to give.
func TestTheTowerBelowAndTheCentreAboveAreStillNotThisPositions(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: neighbouringTRACON(), Terminal: ottawasOwn(),
		Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)

	// The walk stopped at twelve thousand rather than running into the centre's
	// sky above it.
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
}

// An aircraft levelled at the top of this airspace is still inside it, so
// leaving the airspace cannot be what hands it on. With a cruise above, it is
// handed on from there.
func TestAnAircraftAtTheTopOfThisAirspaceIsHandedOn(t *testing.T) {
	board := cleared("4776", 12000)
	board.strip.CruiseAltitudeFt = 32000
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)
	require.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)

	// Levelled at what it was given, still inside the terminal area.
	h.World(out(12, 45, 12000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "nobody handed the aircraft on")
	assert.Contains(t, result.Transmission.Text, "contact Montreal")
	assert.Equal(t, "center", departureState(t, h).HandedTo)

	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"altitudeFt":12000`)
}

// Still climbing to its level, the aircraft is not handed on yet.
func TestAnAircraftStillClimbingIsNotHandedOnEarly(t *testing.T) {
	board := cleared("4776", 12000)
	board.strip.CruiseAltitudeFt = 32000
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)

	h.World(out(8, 45, 6000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, departureState(t, h).HandedTo)
}

// An aircraft at the level it is going to stays until it leaves this airspace
// laterally.
func TestAnAircraftWithNoHigherToGoIsNotHandedOnForIt(t *testing.T) {
	// No cruise on the strip: the clearance's level was the whole of it.
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: terminal(), Strips: cleared("4776", 9000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)
	require.Equal(t, 9000, departureState(t, h).Climb.AltitudeFt)

	h.World(out(12, 45, 9000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, departureState(t, h).HandedTo)
}

// publishing is the neighbouring field listing these terminal channels.
func publishing(channels ...contract.FrequencyHz) contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYND" {
			return nil, nil
		}
		var out []contract.StationView
		for i, channel := range channels {
			out = append(out, contract.StationView{
				ID: fmt.Sprintf("CYND_DEP_%d", i+1), Facility: "CYND",
				Role: contract.RoleDeparture, FrequencyHz: channel,
			})
		}
		return out, nil
	})
}

// A volume filed under a field that publishes this position's own channel is
// this position's sky: the same controller, listed by both fields.
func TestAVolumeFiledUnderAFieldPublishingThisChannelIsThisPositionsSky(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: neighbouringTRACON(), Terminal: noneOfOttawas(),
		Stations: publishing(departureChannel), Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(),
		"Ottawa departure, test one two three, two thousand climbing")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain one two thousand",
		"the same controller's sky, whichever field it is filed under")

	quiet, err := h.World(out(8, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if quiet.Transmission != nil {
		assert.NotContains(t, quiet.Transmission.Text, "contact")
	}
	assert.Empty(t, departureState(t, h).HandedTo)
}

// A field listing other channels is another controller.
func TestAVolumeFiledUnderAFieldWithOtherChannelsIsNot(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: neighbouringTRACON(), Terminal: noneOfOttawas(),
		Stations: publishing(127700000), Strips: cleared("4776", 35000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "Ottawa departure, test one two three, two thousand climbing")
	require.NoError(t, err)

	handed, err := h.World(out(8, 45, 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	assert.Contains(t, handed.Transmission.Text, "contact")
}

// The initial level Delivery cleared, below the cruise it promised, is one the
// aircraft holds. This position does not lower it for being above its own
// airspace.
func TestAnInitialLevelAboveThisAirspaceIsNotTakenAway(t *testing.T) {
	board := cleared("4776", 35000)
	board.strip.AltitudeFt, board.strip.CruiseAltitudeFt = 16000, 38000
	h, said := checkingIn(t, board, out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain", "a level the aircraft holds is not lowered")
	assert.Nil(t, departureState(t, h).Climb)
}
