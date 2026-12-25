package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// board is the public departure record this position reads.
type board struct{ strip contract.Strip }

func (b *board) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b *board) Withdraw(context.Context, string, string) error     { return nil }
func (b *board) Strip(context.Context, string) (contract.Strip, bool, error) {
	return b.strip, b.strip.FlightID != "", nil
}

// departing is a strip written by a terminal facility: cleared to a level it
// owned, working toward the level the pilot filed.
func departing(assigned, cruise int) *board {
	return &board{strip: contract.Strip{
		FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYHM", AltitudeFt: assigned, CruiseAltitudeFt: cruise,
		SquawkCode: "1374", ClearanceID: "cx-1", IssuedBy: "CYOW_DEL",
	}}
}

func enroute(t *testing.T, model contract.LanguageModel, strips contract.Strips, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(), Strips: strips,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(world)
	return h
}

// The clearance told the pilot to expect their filed level some minutes after
// departure. The centre gives it at check-in without being asked.
func TestCheckingInIsAnsweredWithTheRestOfTheClimb(t *testing.T) {
	// FL340 is an even level, right for westbound (FAA JO 7110.65 4-5-2). This
	// climb is bound by that rule just as a requested one is.
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 13000, 270))

	result, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level three four zero")
	assert.Equal(t, "TEST123, radar contact, climb and maintain flight level three four zero.",
		result.Transmission.Text, "the callsign opens the transmission once")
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback, "a level has to come back")

	state := centerState(t, h)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 34000, state.Assigned.AltitudeFt)
}

// With no climb owed, the check-in is answered with radar contact alone.
func TestCheckingInWithNothingOwedIsJustRadarContact(t *testing.T) {
	for name, at := range map[string]struct {
		strips contract.Strips
		world  contract.WorldView
	}{
		"no strip at all": {&board{}, flying(-74, 13000, 270)},
		"no cruise on the strip": {
			departing(34000, 0), flying(-74, 13000, 270),
		},
		"already at the level": {
			departing(12000, 34000), flying(-74, 34000, 270),
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := enroute(t, judging("check_in", 0.95, map[string]string{}), at.strips, at.world)
			result, err := h.Pilot(context.Background(), "centre, test one two three with you")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "radar contact")
			assert.NotContains(t, result.Transmission.Text, "climb and maintain")
			assert.Nil(t, centerState(t, h).Assigned)
		})
	}
}

// The climb on check-in is bound by the same rules as a requested one: a level
// in another controller's airspace is theirs to give.
func TestTheClimbOnCheckInIsBoundedLikeAnyOther(t *testing.T) {
	// West of 80°W is Toronto's at every level.
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-81, 13000, 270))
	result, err := h.Pilot(context.Background(), "centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "climb and maintain flight level three four zero")
}

// A filed level that is wrong for the direction of flight is not assigned, but
// the aircraft is not left where the SID put it either: it is climbed to the
// right level below.
func TestAWrongDirectionCruiseIsClimbedToTheLevelBelowIt(t *testing.T) {
	// Eastbound wants an odd level; the strip says an even one.
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 13000, 90))
	result, err := h.Pilot(context.Background(), "centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact, climb and maintain flight level three three zero.",
		result.Transmission.Text)
}

// One centre hands to the next by the same rule as every other handoff here:
// whoever owns the airspace the aircraft is in. Phase of flight and distance
// play no part.
func TestOneCentreHandsToTheNext(t *testing.T) {
	// Checking in climbing, the aircraft is first assigned its cruise and then
	// handed on flying it.
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 13000, 270))
	_, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	require.NotNil(t, centerState(t, h).Assigned)

	// West of 80°W is Toronto's.
	h.World(flying(-81, 34000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto")
	assert.Equal(t, "center", centerState(t, h).HandedTo)

	// The handoff carries the level to the controller taking the aircraft.
	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"altitudeFt":34000`)
}

// An aircraft that has not left this airspace is not handed on.
func TestAnAircraftStillInThisCentresAirspaceIsNotHandedOn(t *testing.T) {
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 34000, 270))
	_, err := h.Pilot(context.Background(), "centre, test one two three with you")
	require.NoError(t, err)

	h.World(flying(-76, 34000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// Radar contact is said once, at identification, and not again with each repeat
// of the level.
func TestAskingForTheAssignedLevelAgainDoesNotSayRadarContact(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "34000"}},
	}}
	h := enroute(t, model, departing(12000, 34000), flying(-74, 13000, 270))
	first, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.Contains(t, first.Transmission.Text, "radar contact")
	require.Contains(t, first.Transmission.Text, "climb and maintain flight level three four zero")

	again, err := h.Pilot(context.Background(), "request flight level three four zero")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three four zero.", again.Transmission.Text)
}

// Every level between the aircraft and the one it filed is held by the traffic
// ahead. The pilot is told so and told to expect the rest, as a request for the
// level would be answered.
func TestCheckingInBehindTrafficSaysTheClimbIsOwed(t *testing.T) {
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "dal114", AltitudeFt: 34000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: airspace(), Strips: departing(12000, 34000), Levels: book,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(participant(westbound(13000), "dal114", 270, 2, 13500, 270, 400))

	result, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, radar contact, unable flight level three four zero due traffic, expect higher.",
		result.Transmission.Text)
	assert.Equal(t, 34000, centerState(t, h).WantedFt, "still owed, and given when the traffic is clear")
}

// Nothing this position has said can be read back to it yet, so a first call
// judged a readback is the check-in.
func TestAFirstCallReadAsAReadbackIsTheCheckIn(t *testing.T) {
	h := enroute(t, judging("readback", 0.98, map[string]string{"altitude_ft": "34000"}),
		departing(12000, 34000), flying(-74, 13000, 270))

	result, err := h.Pilot(context.Background(), "Montreal centre, test one two three, climb flight level three four zero, passing one three thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.NotContains(t, result.Transmission.Text, "say again")
	assert.Equal(t, "CZUL_CTR", centerState(t, h).IdentifiedBy)
}

// A SID takes an aircraft to its top altitude and no further, and the next
// radar controller gives the expected level. The strip carries that level as
// its altitude, with or without a separate cruise.
func TestAClimbViaDepartureIsClimbedToTheLevelItExpects(t *testing.T) {
	for name, strip := range map[string]func() *board{
		"expected level as the strip's altitude": func() *board {
			b := departing(34000, 0)
			b.strip.ClimbVia = true
			return b
		},
		"expected level as the cruise": func() *board {
			b := departing(12000, 34000)
			b.strip.ClimbVia = true
			return b
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := enroute(t, judging("check_in", 0.95, map[string]string{}), strip(), flying(-74, 13000, 270))
			result, err := h.Pilot(context.Background(), "centre, test one two three with you")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, radar contact, climb and maintain flight level three four zero.",
				result.Transmission.Text)
		})
	}
}
