package departure_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// toronto is the destination on the strip, carrying the variation a field reads
// off its own runway numbers.
var toronto = contract.Airport{
	ICAO: "CYYZ", Name: "Toronto Pearson",
	LatitudeDeg: 43.6772, LongitudeDeg: -79.6306,
	MagneticVariationDeg: -10.5, MagneticVariationKnown: true,
}

// knownFields answers for the departure field and for where the aircraft is
// going, which is what a vector on course needs.
func knownFields() contract.Airports {
	return contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		if strings.EqualFold(strings.TrimSpace(icao), "CYYZ") {
			return toronto, true, nil
		}
		return airports().Airport(ctx, icao)
	})
}

// vectoring is a Departure position with a board behind it, hearing an
// identified aircraft ask to be turned on course.
func vectoring(t *testing.T, board contract.Strips, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000"},
	}}, next...)}
	h := working(t, departure.Dependencies{
		Model: model, Airports: knownFields(), Airspace: terminal(), Strips: board,
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	return h
}

// The course to the destination is computed from the map and turned into a
// magnetic heading with the departure field's own variation.
func TestAPilotAskingForVectorsIsTurnedOnCourse(t *testing.T) {
	h := vectoring(t, cleared("4776", 5000),
		judgementStub{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}})

	result, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "fly heading")
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback, "a heading is flown, so it comes back")

	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Greater(t, state.Vector.HeadingDeg, 0)
	assert.LessOrEqual(t, state.Vector.HeadingDeg, 360, "001 to 360, and never zero")
	assert.Equal(t, "CYYZ", state.Vector.Toward, "toward what the clearance says, not what was heard")
}

// The vector lasts until somebody ends it, and the pilot may ask for that.
func TestResumingOwnNavigationEndsTheVector(t *testing.T) {
	h := vectoring(t, cleared("4776", 5000),
		judgementStub{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}},
		judgementStub{Intent: "resume_own_navigation", Confidence: 0.95, Slots: map[string]string{}})

	_, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, departureState(t, h).Vector)

	result, err := h.Pilot(context.Background(), "request own navigation")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "resume own navigation")
	assert.Nil(t, departureState(t, h).Vector, "the aeroplane has its route back")
}

// An aircraft that was never turned has nothing to resume from.
func TestResumingWithNoVectorInForceJustAcknowledges(t *testing.T) {
	h := vectoring(t, cleared("4776", 5000),
		judgementStub{Intent: "resume_own_navigation", Confidence: 0.95, Slots: map[string]string{}})

	result, err := h.Pilot(context.Background(), "resuming own navigation")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "resume own navigation")
}

// Without a destination on the strip this position says unable rather than
// guessing a heading.
func TestNoDestinationOnTheBoardMeansNoVector(t *testing.T) {
	empty := cleared("4776", 5000)
	empty.strip.DestinationICAO = ""
	h := vectoring(t, empty,
		judgementStub{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}})

	result, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "unable vectors")
	assert.Nil(t, departureState(t, h).Vector)
}

// A vector is radar control, so an unidentified aircraft is not given one.
func TestAnUnidentifiedAircraftIsNotVectored(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model:    judging("vector_request", 0.95, map[string]string{}),
		Airports: knownFields(), Airspace: terminal(), Strips: cleared("4776", 5000),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "fly heading")
	assert.Nil(t, departureState(t, h).Vector)
}

// A vector is assigned in five-degree steps, however exact the computed course.
func TestAnAssignedHeadingIsAWholeFiveDegrees(t *testing.T) {
	h := vectoring(t, cleared("4776", 5000),
		judgementStub{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}})

	result, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	heading := departureState(t, h).Vector.HeadingDeg
	assert.Zero(t, heading%5, "heading %d is not one a controller would assign", heading)
	assert.NotContains(t, result.Transmission.Text, "niner.",
		"and it is not said as one either")
}

// vectoredOnCourse is a departure that has checked in, asked for vectors on
// course and been given them. The model's first two turns are those calls.
func vectoredOnCourse(t *testing.T, model *speaking) *scenario.Harness {
	t.Helper()
	h := working(t, departure.Dependencies{
		Model: model, Airports: knownFields(), Airspace: terminal(), Strips: cleared("4776", 5000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, departureState(t, h).Vector)
	return h
}

// A heading readback is checked against the vector, with no climb outstanding.
func TestAHeadingReadBackCorrectlyIsAccepted(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"heading_deg": "250"}},
	}}
	h := vectoredOnCourse(t, model)

	result, err := h.Pilot(context.Background(), "fly heading two five zero")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission,
		"a correct readback is answered with silence, which is what a radar frequency sounds like")
	assert.True(t, departureState(t, h).Vector.ReadBack)
}

// A heading read back wrongly is corrected with the heading this position
// actually assigned, never with the model's idea of one.
func TestAHeadingReadBackWronglyIsCorrected(t *testing.T) {
	model := &speaking{
		turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
			{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"heading_deg": "205"}},
		},
		readback: readBackWrongly("heading", "250", "205"),
	}
	h := vectoredOnCourse(t, model)
	assigned := departureState(t, h).Vector.HeadingDeg
	require.NotEqual(t, 205, assigned)
	// The check quotes the heading this position actually gave.
	model.readback = readBackWrongly("heading", fmt.Sprintf("%03d", assigned), "205")

	result, err := h.Pilot(context.Background(), "fly heading two zero five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "negative. fly heading")

	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, assigned, state.Vector.HeadingDeg, "the heading is unchanged; only the saying of it")
	assert.False(t, state.Vector.ReadBack)
}

// A vector's readback timer is about the vector, whether or not there is a
// climb.
func TestAVectorNobodyReadBackIsAskedAbout(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}},
	}}
	h := vectoredOnCourse(t, model)
	// The cockpit has played it, so silence from here on is a missing readback.
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: departureState(t, h).Vector.ID, Delivered: true})
	require.NoError(t, err)

	overdue := departureState(t, h).Vector.ID + ":readback"
	result, err := h.Advance(readbackWindow).
		TimerID(context.Background(), overdue, "departure.readback_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Contains(t, result.Transmission.Text, "verify readback. fly heading")
}

// A first call from an aircraft this position has never spoken to is a
// check-in, whatever the model made of the words: there is nothing outstanding
// to read back. "Climbing five thousand via three thousand" is easily judged a
// readback, and "say again" would leave the aircraft unidentified.
func TestAFirstCallJudgedAReadbackIsStillACheckIn(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model:    judging("readback", 0.95, map[string]string{"altitude_ft": "5000"}),
		Airports: airports(), Airspace: terminal(), Strips: cleared("4776", 5000),
	})
	h.World(out(4, 45, 2500))

	result, err := h.Pilot(context.Background(), "Ottawa departure AC21 climbing 5000 via 3000")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact",
		"an opening call is answered, not refused")
	assert.NotContains(t, result.Transmission.Text, "say again")
	assert.True(t, departureState(t, h).Identified)
}

// Once identified, a readback of nothing does not re-identify the aircraft.
func TestAReadbackOfNothingAfterIdentificationIsStillSayAgain(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{}},
	}}
	h := working(t, departure.Dependencies{
		Model: model, Airports: knownFields(), Airspace: terminal(), Strips: cleared("4776", 0),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	require.Nil(t, departureState(t, h).Climb, "nothing was assigned, so nothing is outstanding")

	result, err := h.Pilot(context.Background(), "roger that one")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say again")
}

// fixes answers for the points on these tests' routes.
func fixes() contract.Fixes {
	known := map[string]contract.Fix{
		"TUKIR": {Ident: "TUKIR", LatitudeDeg: 44.9019, LongitudeDeg: -76.3167},
		"ILUSI": {Ident: "ILUSI", LatitudeDeg: 43.9000, LongitudeDeg: -78.5000},
		"YOW":   {Ident: "YOW", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692},
	}
	return contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := known[strings.ToUpper(ident)]
		return fix, found, nil
	})
}

// vectorSID is CYOW with a radar-vectored departure procedure: every runway,
// and no transitions, so the aircraft flies the initial climb and waits to be
// turned.
func vectorSID() contract.Airports {
	return contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		airport, found, err := knownFields().Airport(ctx, icao)
		if err != nil || !found || airport.ICAO != "CYOW" {
			return airport, found, err
		}
		airport.Procedures = []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "CYOW4",
			Runways:   []string{"04", "07", "14", "22", "25", "32"},
			ClimbToFt: 780, RadarVectored: true,
		}}
		return airport, true, nil
	})
}

// departing is a check-in from an aircraft cleared on a procedure, with a route
// to join.
func departing(t *testing.T, board contract.Strips, airports contract.Airports) (*scenario.Harness, string) {
	t.Helper()
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports, Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	h.World(out(4, 45, 2500))
	result, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

// A radar-vectored SID owes the aircraft a turn, so this position gives it
// without being asked.
func TestAVectorSIDIsVectoredWithoutBeingAskedTo(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h, said := departing(t, board, vectorSID())

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "climb and maintain five thousand")
	assert.Contains(t, said, "fly heading")
	assert.Contains(t, said, "vectors to TUKIR",
		"toward the first point on its own route, and said so")
	// One transmission, and the callsign opens it once.
	assert.Equal(t, 1, strings.Count(said, "TEST123"), said)
	assert.Equal(t, "TEST123, radar contact, four miles northeast of Ottawa, "+
		"climb and maintain five thousand, fly heading two four zero, vectors to TUKIR.", said)

	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, "TUKIR", state.Vector.Toward)
	assert.Zero(t, state.Vector.HeadingDeg%5)
	// TUKIR is southwest of Ottawa; the heading is magnetic, so west of the
	// true course by the field's own variation.
	assert.Greater(t, state.Vector.HeadingDeg, 200)
	assert.Less(t, state.Vector.HeadingDeg, 280)
}

// The climb and the vector go out in one transmission, so they share an ID and
// one readback answers both.
func TestTheClimbAndTheVectorAreOneTransmission(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h, said := departing(t, board, vectorSID())

	state := departureState(t, h)
	require.NotNil(t, state.Climb)
	require.NotNil(t, state.Vector)
	assert.Equal(t, state.Climb.ID, state.Vector.ID)
	assert.Equal(t, state.Climb.Text, state.Vector.Text,
		"a reminder that quoted half of it would ask the pilot to confirm "+
			"something this position never said on its own")
	assert.Equal(t, "TEST123, climb and maintain five thousand, fly heading two four zero, vectors to TUKIR.",
		state.Climb.Text, "what comes back is the instruction, not the identification")
	assert.Contains(t, said, "radar contact, four miles northeast of Ottawa, climb and maintain five thousand")
}

// A check-in's climb and vector are one transmission, and are corrected,
// reminded and confirmed as one. The correction repeats the instruction, not
// the identification.
func TestACorrectedCheckInStaysOneReadback(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{}},
	}}
	h := working(t, departure.Dependencies{
		Model: model, Airports: vectorSID(), Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	h.World(out(4, 45, 2500))
	checkIn, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, checkIn.Transmission)
	first := departureState(t, h).Climb.ID
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: first, Delivered: true})
	require.NoError(t, err)

	model.readback = readBackWrongly("heading", "240", "FL240")
	corrected, err := h.Pilot(context.Background(), "climb and maintain five thousand, flight level two four zero, vectors to TUKIR")
	require.NoError(t, err)
	require.NotNil(t, corrected.Transmission)
	assert.Equal(t, "TEST123, negative. climb and maintain five thousand, fly heading two four zero, vectors to TUKIR.",
		corrected.Transmission.Text, "the instruction again, without the identification")

	state := departureState(t, h)
	assert.Equal(t, corrected.Transmission.ID, state.Climb.ID, "the climb is corrected with the heading")
	assert.Equal(t, state.Climb.ID, state.Vector.ID)

	stale, err := h.Advance(time.Minute).Fire(context.Background(),
		contract.TimerChange{ID: first + ":readback", Kind: "departure.readback_overdue"})
	require.NoError(t, err)
	assert.Nil(t, stale.Transmission, "the check-in's own clock is over: it was corrected")

	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: corrected.Transmission.ID, Delivered: true})
	require.NoError(t, err)
	model.readback = readBackCorrectly()
	_, err = h.Pilot(context.Background(), "climb and maintain five thousand, fly heading two four zero, vectors to TUKIR")
	require.NoError(t, err)
	state = departureState(t, h)
	assert.True(t, state.Climb.ReadBack, "one readback answers the whole transmission")
	assert.True(t, state.Vector.ReadBack)
}

// A procedure that is not radar vectored is flown as published.
func TestAProcedureWithNoVectorSegmentIsNotVectored(t *testing.T) {
	plain := contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		airport, found, err := knownFields().Airport(ctx, icao)
		if err != nil || !found || airport.ICAO != "CYOW" {
			return airport, found, err
		}
		airport.Procedures = []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "CYOW4", RadarVectored: false,
		}}
		return airport, true, nil
	})
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h, said := departing(t, board, plain)

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "fly heading")
	assert.Nil(t, departureState(t, h).Vector)
}

// A route that names no fix this console can find leaves the aircraft
// unvectored rather than turned toward a guess.
func TestAVectorSIDWithNoUsableRouteIsNotVectored(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "Q806 J54"
	h, said := departing(t, board, vectorSID())

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "fly heading")
	assert.Nil(t, departureState(t, h).Vector)
}

// Asked for a vector, this position turns the aircraft toward the first point
// on its route rather than toward the airport at the end of it.
func TestAVectorOnRequestGoesToTheRouteFixRatherThanTheDestination(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
			{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}},
		}},
		Airports: knownFields(), Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "vectors to TUKIR")
	assert.Equal(t, "TUKIR", departureState(t, h).Vector.Toward)
}

// With no fix port at all, or a route that resolves to nothing, a requested
// vector goes toward the destination.
func TestWithoutAFixPortTheVectorStillGoesToTheDestination(t *testing.T) {
	h := vectoring(t, cleared("4776", 5000),
		judgementStub{Intent: "vector_request", Confidence: 0.95, Slots: map[string]string{}})

	result, err := h.Pilot(context.Background(), "request vectors on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "fly heading")
	assert.Equal(t, "CYYZ", departureState(t, h).Vector.Toward)
}

// A five-letter waypoint is a word. A navaid is not, and is spelled out.
func TestAFixIsSaidTheWayAControllerSaysIt(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT YOW V300"
	_, said := departing(t, board, vectorSID())
	assert.Contains(t, said, "vectors to Yankee Oscar Whiskey")
	assert.NotContains(t, said, "vectors to YOW")
}

// legsSID is a procedure published with its legs, shaped like CYYZ's DEDKI5:
// off 25 a heading leg to a thousand feet, then a vector leg on a published
// heading, then the fixes the aircraft rejoins at. Off 07 the procedure is
// flown on its own, with no vectors in it.
func legsSID() contract.Airports { return legsSIDTurning(270) }

// legsSIDTurning is that procedure with its vector leg on a given heading.
func legsSIDTurning(vectorHeading int) contract.Airports {
	return contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		airport, found, err := knownFields().Airport(ctx, icao)
		if err != nil || !found || airport.ICAO != "CYOW" {
			return airport, found, err
		}
		airport.Procedures = []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "TEST5", Runways: []string{"07", "25"},
			RadarVectored: true, Transitions: []string{"TUKIR"},
			Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentRunway, Transition: "RW25", Runways: []string{"25"}, Legs: []contract.ProcedureLeg{
					{Path: "VA", CourseDeg: 250, AltitudeFt: 1000, AltitudeRule: "+"},
					{Path: "VM", CourseDeg: vectorHeading},
					{Path: "DF", Fix: "ILUSI"},
				}},
				{Kind: contract.SegmentRunway, Transition: "RW07", Runways: []string{"07"}, Legs: []contract.ProcedureLeg{
					{Path: "CF", Fix: "YOW"},
					{Path: "TF", Fix: "ILUSI"},
				}},
				{Kind: contract.SegmentEnroute, Transition: "TUKIR", Legs: []contract.ProcedureLeg{
					{Path: "IF", Fix: "ILUSI"}, {Path: "TF", Fix: "TUKIR"},
				}},
			},
		}}
		return airport, true, nil
	})
}

// departingOff checks an aircraft in after Tower has said which runway it left.
func departingOff(t *testing.T, runway string) (*scenario.Harness, string) {
	t.Helper()
	return departingOffWith(t, runway, legsSID())
}

func departingOffWith(t *testing.T, runway string, airports contract.Airports) (*scenario.Harness, string) {
	t.Helper()
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "TEST5"
	board.strip.DepartureTransition = "TUKIR"
	board.strip.Route = "TEST5 TUKIR Q806 ILUSI TICAT1"
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports, Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	if runway != "" {
		_, err := h.Coordination(context.Background(), towerHandoff(runway))
		require.NoError(t, err)
	}
	h.World(out(4, 45, 2500))
	result, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

// The procedure publishes both halves of the vector: the heading its vector leg
// flies, and the fix after it where the aircraft rejoins.
func TestTheVectorIsTheOneTheProcedurePublishes(t *testing.T) {
	h, said := departingOff(t, "25")

	assert.Contains(t, said, "fly heading two seven zero, vectors to ILUSI")
	assert.NotContains(t, said, "TUKIR", "not the far end of the route")
	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, 270, state.Vector.HeadingDeg)
	assert.Equal(t, "ILUSI", state.Vector.Toward)
}

// A published vector heading is still assigned in five-degree steps.
func TestAPublishedHeadingIsAssignedInFives(t *testing.T) {
	h, said := departingOffWith(t, "25", legsSIDTurning(267))

	assert.Contains(t, said, "fly heading two six five, vectors to ILUSI")
	assert.Equal(t, 265, departureState(t, h).Vector.HeadingDeg)
}

// Off a runway whose transition has no vector leg, the aircraft flies the
// procedure on its own and is not turned.
func TestARunwayFlownOnItsOwnIsNotVectored(t *testing.T) {
	h, said := departingOff(t, "07")

	assert.NotContains(t, said, "fly heading")
	assert.Nil(t, departureState(t, h).Vector)
}

// Without the runway, the vector leg cannot be read, and a turn read off
// somebody else's runway is not issued.
func TestWithoutTheRunwayNoTurnIsGuessed(t *testing.T) {
	h, said := departingOff(t, "")

	assert.NotContains(t, said, "fly heading")
	assert.Nil(t, departureState(t, h).Vector)
}

// CYOW4 as the file publishes it off 07: a heading leg and then vectors on the
// runway heading, with no fix after them.
func vectorsOnlySID() contract.Airports {
	return contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		airport, found, err := knownFields().Airport(ctx, icao)
		if err != nil || !found || airport.ICAO != "CYOW" {
			return airport, found, err
		}
		airport.Procedures = []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "CYOW4", Runways: []string{"07"}, RadarVectored: true,
			Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentRunway, Transition: "RW07", Runways: []string{"07"}, Legs: []contract.ProcedureLeg{
					{Path: "VA", CourseDeg: 71, AltitudeFt: 780, AltitudeRule: "+"},
					{Path: "VM", CourseDeg: 71},
				}},
			},
		}}
		return airport, true, nil
	})
}

// A vector leg with nothing after it is flown on the runway heading, and the
// vector the controller then gives is toward the route.
func TestAVectorsOnlySIDIsTurnedTowardTheRoute(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "CYOW4 TUKIR Q806 ILUSI TICAT1"
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: vectorsOnlySID(), Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	_, err := h.Coordination(context.Background(), towerHandoff("07"))
	require.NoError(t, err)
	h.World(out(4, 45, 2500))
	result, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "vectors to TUKIR")
	assert.NotContains(t, result.Transmission.Text, "heading zero seven", "not the runway heading")
	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Greater(t, state.Vector.HeadingDeg, 180, "TUKIR is to the southwest")
	assert.Less(t, state.Vector.HeadingDeg, 270)
}

// The turn a vector SID owes is about the route, not the traffic, so it is
// given even when the climb waits for traffic.
func TestAVectorSIDIsTurnedEvenWhenTheClimbWaitsForTraffic(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	book := bookWith("b738", 5000)
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: vectorSID(), Airspace: terminal(), Strips: board, Fixes: fixes(), Levels: book,
	})
	h.World(ahead(out(4, 45, 2500), "b738", 1, 2700))

	result, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	said := result.Transmission.Text
	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "climb and maintain five thousand", "the level is held by the traffic")
	assert.Contains(t, said, "vectors to TUKIR", "and the turn is not")
	assert.True(t, result.Transmission.RequiresReadback, "a heading has to come back")
	require.NotNil(t, departureState(t, h).Vector)
}

// A vector the check-in could not give goes with the climb once the traffic
// clears.
func TestTheOwedClimbCarriesTheVectorTheCheckInCouldNot(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	// TUKIR cannot be found at the check-in, so there is nowhere to turn
	// toward yet.
	var located atomic.Bool
	known := fixes()
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: vectorSID(), Airspace: terminal(), Strips: board, Levels: bookWith("b738", 5000),
		Fixes: contract.FixesFunc(func(ctx context.Context, ident string, lat, lon float64) (contract.Fix, bool, error) {
			if !located.Load() {
				return contract.Fix{}, false, nil
			}
			return known.Fix(ctx, ident, lat, lon)
		}),
	})
	h.World(ahead(out(4, 45, 2500), "b738", 1, 2700))
	_, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.Nil(t, departureState(t, h).Vector)
	require.Equal(t, 5000, departureState(t, h).WantedFt)

	// The traffic has gone, and TUKIR can be found.
	located.Store(true)
	h.World(out(6, 45, 3500))
	cleared, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "climb and maintain five thousand")
	assert.Contains(t, cleared.Transmission.Text, "vectors to TUKIR")
	require.NotNil(t, departureState(t, h).Vector)
}

// A vector can be outstanding with no climb at all, and its readback clock
// restarts without one.
func TestAVectorsReadbackClockRestartsWithoutAClimb(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: vectorSID(), Airspace: terminal(), Strips: board, Fixes: fixes(), Levels: bookWith("b738", 5000),
	})
	h.World(ahead(out(4, 45, 2500), "b738", 1, 2700))
	checkIn, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	state := departureState(t, h)
	require.Nil(t, state.Climb, "the climb is held for traffic")
	require.NotNil(t, state.Vector, "and the vector is given")

	var armed *contract.TimerChange
	for i := range checkIn.Timers {
		if checkIn.Timers[i].Kind == "departure.readback_overdue" {
			armed = &checkIn.Timers[i]
		}
	}
	require.NotNil(t, armed)

	// The pilot has keyed up since the clock was set.
	h.Captured(armed.ArmedAtTurn + 1)
	fired, err := h.Fire(context.Background(), *armed)
	require.NoError(t, err)
	assert.Nil(t, fired.Transmission, "nobody is reminded mid-transmission")
	require.NotEmpty(t, fired.Timers, "the clock is restarted")
	assert.Equal(t, armed.ID, fired.Timers[0].ID, "for the vector it was set for")
}

// Cleared with no departure procedure, the aircraft is on runway heading with
// nothing to join, so the turn toward its first fix is given on contact.
func TestADepartureWithNoProcedureIsVectoredToItsFirstFix(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = ""
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h, said := departing(t, board, knownFields())

	assert.Contains(t, said, "radar contact")
	assert.Contains(t, said, "climb and maintain five thousand")
	assert.Contains(t, said, "vectors to TUKIR")
	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, "TUKIR", state.Vector.Toward)
}

// A clearance on a procedure this field does not publish cannot be read here,
// so the aircraft is not turned on it.
func TestAProcedureTheFieldDoesNotPublishIsNotVectored(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "NOSUCH1"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h, said := departing(t, board, knownFields())

	assert.NotContains(t, said, "fly heading")
	assert.Nil(t, departureState(t, h).Vector)
}

// The check-in's climb is still owed its readback when the vector it went out
// with ends. Its reminder must not repeat the cancelled heading, and ending the
// vector must not end the climb's clock.
func TestAClimbOutlivesTheVectorItWentOutWith(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
		{Intent: "resume_own_navigation", Confidence: 0.95, Slots: map[string]string{}},
	}}
	h := working(t, departure.Dependencies{
		Model: model, Airports: vectorSID(), Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	checkIn := departureState(t, h).Climb.ID
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: checkIn, Delivered: true})
	require.NoError(t, err)

	resumed, err := h.Pilot(context.Background(), "request own navigation")
	require.NoError(t, err)
	require.NotNil(t, resumed.Transmission)
	require.Contains(t, resumed.Transmission.Text, "resume own navigation")
	for _, timer := range resumed.Timers {
		assert.False(t, timer.Cancel && timer.ID == checkIn+":readback", "the climb's clock is still running")
	}
	state := departureState(t, h)
	require.NotNil(t, state.Climb)
	assert.Equal(t, "TEST123, climb and maintain five thousand.", state.Climb.Text)

	reminder, err := h.Advance(time.Minute).Fire(context.Background(),
		contract.TimerChange{ID: checkIn + ":readback", Kind: "departure.readback_overdue"})
	require.NoError(t, err)
	require.NotNil(t, reminder.Transmission, reminder.NoActionReason)
	assert.Equal(t, "TEST123, verify readback. climb and maintain five thousand.", reminder.Transmission.Text)
}
