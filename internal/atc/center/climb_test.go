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

// The clearance told this pilot to expect their filed level some minutes after
// departure, and this is the position that keeps that promise. Making them ask
// for it is making them chase a clearance they were already given.
//
// Reported from the cockpit: checked in with the centre after the departure
// handoff and was not cleared to cruise until they asked.
func TestCheckingInIsAnsweredWithTheRestOfTheClimb(t *testing.T) {
	// FL340 is an even level, which is westbound. 4-5-2 decides that and this
	// climb is bounded by it exactly as a requested one would be.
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

// Nothing is owed where nothing is written down, and saying so is silence.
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

// The two rules a requested climb is bounded by bound this one too, because it
// is the same decision. A level in somebody else's airspace is theirs to give.
func TestTheClimbOnCheckInIsBoundedLikeAnyOther(t *testing.T) {
	// West of eighty degrees is Toronto's, whatever the level.
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-81, 13000, 270))
	result, err := h.Pilot(context.Background(), "centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "climb and maintain flight level three four zero")
}

// A filed level that is wrong for the direction of flight is not assigned, and
// the aircraft is not left where the SID put it either: it is climbed to the
// right level below it. Out of Hanoi AC21 checked in tracking 174 magnetic
// with FL380 filed and heard "radar contact" alone (C68).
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

// One centre hands to the next at the boundary between them, which is the same
// decision as every other handoff here: whoever owns the sky the aircraft is
// in. Nothing reads phase of flight or distance.
//
// On the CYOW to CYHM route this happens early — Toronto Centre owns the sky at
// FL340 from a little west of Ottawa onward — so it is the first thing that
// happens to an aircraft that has just levelled off.
func TestOneCentreHandsToTheNext(t *testing.T) {
	// Checking in climbing, so this centre assigns the cruise and then hands the
	// aircraft on flying it — which is the order it happens in.
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 13000, 270))
	_, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	require.NotNil(t, centerState(t, h).Assigned)

	// West of eighty degrees is Toronto's.
	h.World(flying(-81, 34000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto")
	assert.Equal(t, "center", centerState(t, h).HandedTo)

	// And it carries the level to the controller taking the aircraft.
	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"altitudeFt":34000`)
}

// An aircraft that has not left is not handed anywhere.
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

// Radar contact is said once. Kept inside the assignment, it came back on every
// repeat of the level: out of Toronto, four requests for FL330 each got "radar
// contact" again.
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

// AC21 checked in at twelve thousand two miles behind DAL114, both owed FL400,
// and heard "radar contact" and nothing else. Every level between here and the
// one it filed is held by the traffic ahead; the pilot is told so and told to
// expect the rest, the way a request for it would have been answered.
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

// Out of CYYZ, the first call to Toronto Centre — "climb flight level three
// seven zero, passing one seven thousand" — was read by the model as a readback
// three times and answered "say again" each time. Nothing this position said
// could be read back to it yet: it is the check-in (C30).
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

// A SID takes an aircraft to its top altitude and no further. "Climb via SID,
// expect flight level three seven zero ten minutes after departure" is a
// promise the next radar controller keeps: out of Cincinnati AC21 checked in
// with Indianapolis Center at 10,600 feet on the HAGOL5 and heard only "radar
// contact" (C51). The strip carries the expected level as its altitude, with
// or without a separate cruise.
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
