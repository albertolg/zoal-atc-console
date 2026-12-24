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

// A departure checking in already has a level: the position that cleared it
// wrote one on the strip. Until a radar controller says it out loud the
// aircraft is climbing to an altitude nobody on frequency has confirmed, which
// is why a real check-in is answered "radar contact, climb and maintain five
// thousand".
//
// This console said only the first half. A live flight noticed, and reported it
// as Departure giving no initial altitude.
func TestCheckingInIsAnsweredWithRadarContactAndTheLevelOnTheBoard(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 5000), out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "climb and maintain five thousand",
		"the level is on the board and the pilot has not heard it from a radar position")

	state := departureState(t, h)
	require.NotNil(t, state.Climb, "and it is this position's assignment now")
	assert.Equal(t, 5000, state.Climb.AltitudeFt)
}

// The level is the strip's and never an invention. A board with nothing on it
// leaves the check-in exactly as it was.
func TestCheckingInWithNoLevelOnTheBoardIsJustRadarContact(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 0), out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}

// A climb-via clearance carries a cruise level rather than an assignment: the
// initial climb belongs to the procedure, and this controller does not have the
// procedure decoded. Saying the cruise level off the runway would be assigning
// a climb nobody cleared.
func TestAClimbViaClearanceGetsNoLevelFromThisPosition(t *testing.T) {
	board := cleared("4776", 23000)
	board.strip.ClimbVia = true

	h, said := checkingIn(t, board, out(4, 45, 2500))
	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}

// A level in somebody else's airspace is not confirmed here, by the same rule
// that refuses one the pilot asks for — but the aircraft is not left without a
// climb because of it. This position gives as much of the clearance as it owns
// and the next one gives the rest, which is what a terminal controller does
// with every departure going to the flight levels.
//
// A live flight reported this as Departure giving no initial altitude at all.
// It had been cleared to FL340, the terminal area tops out at 12,500, and the
// answer to a level this position could not give was silence: radar identified,
// talking to one controller, and holding a level nobody on frequency had said.
func TestALevelBeyondThisAirspaceBecomesTheTopOfThisOne(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 35000), out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "climb and maintain one two thousand",
		"as high as this terminal area goes, and not the flight level on the strip")

	state := departureState(t, h)
	require.NotNil(t, state.Climb)
	assert.Equal(t, 12000, state.Climb.AltitudeFt)
}

// The ceiling is never above what the aircraft is already cleared to. Climbing
// somebody to the top of the airspace when their clearance stops below it is
// this position assigning a level nobody gave them.
func TestTheCeilingNeverExceedsTheClearance(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 8000), out(4, 45, 2500))

	assert.Contains(t, said, "climb and maintain eight thousand")
	assert.Equal(t, 8000, departureState(t, h).Climb.AltitudeFt)
}

// An aircraft that checks in already above this airspace has no climb here to
// be given. It is identified and left alone, and the handoff is what comes next.
func TestNoCeilingAboveAnAircraftThatIsAlreadyOutOfThisAirspace(t *testing.T) {
	h, said := checkingIn(t, cleared("4776", 35000), squawking(out(40, 45, 14000), 4776))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}

// With no published boundary at all there is no ceiling to find, and the level
// on the strip is this position's to confirm: a console that cannot see a
// boundary has no basis to refuse one, which is the same answer the pilot's own
// request gets.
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

// The level it gives is one the pilot has to read back, because half of what
// was said is an instruction.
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

// The defect every departure met: a climb refused because the aircraft was
// still inside the tower's control zone when it asked.
//
// A tower's surface area contains an aircraft climbing out of it, so at
// check-in the volume the aeroplane is in is the tower's — the position that
// handed it over seconds ago. Asking whether the requested level was somewhere
// other than that made every level above the zone somebody else's, and the
// position naming the somebody else was this one: "unable higher, expect higher
// from Ottawa Terminal", said by Ottawa Terminal.
//
// This aircraft is at 2,500 feet, four miles out, inside a control zone that
// goes to 3,000. Eight thousand is inside the terminal area either way, and
// which volume the aeroplane happens to be sitting in while it asks is not
// what decides it.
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

// The terminal area is one volume worked by two positions, and atc.dat types a
// TRACON as approach control. A departure climbing inside the airspace it was
// handed into has not left anybody's, so the boundary being published under the
// other role at the same facility is not a refusal.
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

// And the boundary still holds where it is a real one. Above the terminal area
// the level is the centre's, so this position gives as much as it owns and
// says who gives the rest, rather than giving the centre's level (P51).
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
// given here, and the refusal is still the answer.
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

// P51, DAL1500 out of Atlanta: cleared "climb via SID, expect flight level
// three five zero", so check-in gave no level, and the pilot's request for
// FL350 at seven thousand feet was answered "unable higher, expect higher from
// Atlanta Center" — no level and no frequency. The pilot left the frequency
// inside the terminal area and flew to FL324 talking to nobody.
//
// The request is the climb this position can give, and the top of it is where
// the aircraft is handed on with the centre's frequency.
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

// One TRACON serves several fields, and the boundary file has to file its
// volume under one of them. Ottawa's is filed under CYND — the executive
// airport across the river — because Ottawa Terminal works both.
//
// This cost a live flight everything downstream of it. Requiring the volume to
// carry this position's own airport identifier made every level over CYOW from
// four thousand feet up somebody else's, so the aircraft was radar identified,
// given no climb at all, and left to climb out of the zone on the clearance the
// gate had read to it. The handoff below never asked about the identifier, so
// the two halves of this controller disagreed about the same piece of sky.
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

// Toronto's Class C is filed under Pearson and Billy Bishop alike, and over
// Pearson the smallest owner is Billy Bishop's copy. The sky is still this
// position's, because this airport's own terminal airspace contains it.
func TestThisFieldsOwnTerminalAreaIsThisPositionsSkyWhoeverElseFilesIt(t *testing.T) {
	h, result := checksInUnderANeighbour(t, ottawasOwn())

	assert.Contains(t, result.Transmission.Text, "climb and maintain one two thousand",
		"this airport's terminal area, whoever else's record covers it")
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
}

// Out of Haneda the sky over the departure was a volume X-Plane files under
// Narita, and Departure counted it as its own because it too was an approach
// control: no handoff, and climbs to 24,000 feet in another controller's
// airspace (P44). Another airport's approach is another controller.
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

// And the two answers that matter are still the two that matter: the tower it
// left is below and the centre is above, and neither is this position's to give.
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

// An aircraft that flew exactly what it was told to must not be stranded there.
//
// The ceiling this position assigns is the top of its own airspace, and the
// handoff asks whether the aircraft has left that airspace. Together those are
// a trap: levelled at twelve thousand over Ottawa the aeroplane is at the top of
// the terminal area and therefore still inside it, so it is never handed on and
// sits there with FL320 on its strip and a controller who has nothing left to
// give it. A live flight did exactly that.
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

// Still climbing to it is not there yet. Whoever takes the aircraft next should
// take it at the top, not halfway up.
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

// An aircraft with nothing outstanding stays. The level it has is the level it
// is going to, and leaving this airspace laterally is what hands it on.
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

// Out of Incheon on 125.15, Seoul Departure handed AC21 to Seoul Approach at
// ten thousand feet: the volume overhead is filed under Gimpo, and Gimpo's
// approach told a departure to expect the ILS 14L (P45). Incheon and Gimpo
// publish the same Seoul Departure channels, 125.15 among them. A volume
// filed under a field that publishes this position's own channel is this
// position's sky: the same controller, listed by both.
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

// A field listing other channels is another controller, as at Haneda.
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

// The level Delivery cleared first, below the cruise it promised, is one the
// aircraft holds. Out of Hanoi AC21 was cleared to FL160, the top of the NAH3A,
// with FL380 to expect, and Departure — whose published sky stops at 15,500
// feet — told it to climb and maintain FL150 (P47). The clearance stands.
func TestAnInitialLevelAboveThisAirspaceIsNotTakenAway(t *testing.T) {
	board := cleared("4776", 35000)
	board.strip.AltitudeFt, board.strip.CruiseAltitudeFt = 16000, 38000
	h, said := checkingIn(t, board, out(4, 45, 2500))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain", "a level the aircraft holds is not lowered")
	assert.Nil(t, departureState(t, h).Climb)
}
