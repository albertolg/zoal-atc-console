package departure_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The clearance this aircraft is departing under.
//
// This controller identified by one story — a target near a field it has
// tracked since the gate — and asked anybody further out where they were, when
// the answer was on the board. And it took the level the pilot reported on
// check-in as what they were climbing to, which is hearsay about a clearance
// that is itself a fact.

// posted is a public record with one strip on it.
type posted struct {
	strip contract.Strip
	held  bool
}

func (p *posted) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (p *posted) Withdraw(context.Context, string, string) error     { return nil }
func (p *posted) Strip(_ context.Context, _ string) (contract.Strip, bool, error) {
	return p.strip, p.held, nil
}

func cleared(code string, altitudeFt int) *posted {
	return &posted{held: true, strip: contract.Strip{
		FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYYZ", AltitudeFt: altitudeFt, SquawkCode: code,
		ClearanceID: "cx-1", IssuedBy: "CYOW_DEL",
		IssuedAt: time.Date(2026, 1, 1, 11, 55, 0, 0, time.UTC),
	}}
}

// checkingIn is a Departure position with a board behind it, hearing one
// aircraft check in.
func checkingIn(t *testing.T, board contract.Strips, world contract.WorldView) (*scenario.Harness, string) {
	t.Helper()
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95,
			map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}),
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(world)
	result, err := h.Pilot(context.Background(), "Ottawa departure, test one two three, two thousand climbing five thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

// squawking puts the aircraft's transponder code on the ownship report.
func squawking(view contract.WorldView, code int) contract.WorldView {
	view.Ownship.SquawkCode = code
	return view
}

// 7110.65 5-3-1 b: a target displaying the discrete code this facility assigned
// is identified by it, and that holds where the departure story has run out.
func TestAnAircraftFarOutIsIdentifiedByTheCodeItWasAssigned(t *testing.T) {
	h, said := checkingIn(t, cleared("1541", 23000), squawking(out(45, 60, 9000), 1541))

	assert.Contains(t, said, "radar contact")
	assert.NotContains(t, said, "say position")
	state := departureState(t, h)
	assert.True(t, state.Identified)
	assert.True(t, state.IdentifiedByCode)
}

// Without the board it is the same aircraft in the same place and this
// controller has nothing to identify it with, which is what it did before.
func TestTheSameAircraftFarOutWithNoBoardIsAskedItsPosition(t *testing.T) {
	h, said := checkingIn(t, nil, squawking(out(45, 60, 9000), 1541))

	assert.Contains(t, said, "say position")
	assert.False(t, departureState(t, h).Identified)
}

// Squawking something other than the assignment identifies nobody. The code is
// the whole of the evidence and a different code is different evidence.
func TestAnAircraftSquawkingAnotherCodeIsNotIdentifiedByIt(t *testing.T) {
	h, said := checkingIn(t, cleared("1541", 23000), squawking(out(45, 60, 9000), 4677))

	assert.Contains(t, said, "say position")
	assert.False(t, departureState(t, h).Identified)
}

// A transponder the simulator did not report is zero, which is not a code and
// never matches an assignment.
func TestAnAircraftReportingNoCodeIsNotIdentifiedByIt(t *testing.T) {
	_, said := checkingIn(t, cleared("1541", 23000), out(45, 60, 9000))

	assert.Contains(t, said, "say position")
}

// A clearance out of another field is a real clearance and somebody else's
// departure. Neither its code nor its level is about the aircraft here.
func TestAClearanceFromAnotherFieldIsNotRead(t *testing.T) {
	elsewhere := cleared("1541", 23000)
	elsewhere.strip.Facility = "CYUL"

	h, said := checkingIn(t, elsewhere, squawking(out(45, 60, 9000), 1541))

	assert.Contains(t, said, "say position")
	assert.Zero(t, departureState(t, h).ClearedAltitudeFt)
}

// The aircraft near the field is identified the way it always was, and the
// clearance is written down alongside it.
func TestTheClearedLevelIsRecordedOnIdentification(t *testing.T) {
	h, said := checkingIn(t, cleared("1541", 23000), squawking(out(5, 45, 3000), 1541))

	assert.Contains(t, said, "radar contact, five miles northeast of Ottawa")
	state := departureState(t, h)
	assert.Equal(t, 23000, state.ClearedAltitudeFt, "what the clearance says")
	assert.Equal(t, 5000, state.ReportedAltitudeFt, "and what the pilot said it says")
}

// A Canadian SID carries its own top altitude. The cruise level remains on the
// strip as the flight's request, but Departure must not treat it as authority
// to climb through the SID altitude.
func TestAPublishedSIDClimbDoesNotTurnRequestedCruiseIntoAClearance(t *testing.T) {
	board := cleared("1541", 23000)
	board.strip.PublishedClimb = true
	h, _ := checkingIn(t, board, squawking(out(5, 45, 3000), 1541))

	state := departureState(t, h)
	assert.Zero(t, state.ClearedAltitudeFt)
	assert.Equal(t, 5000, state.ReportedAltitudeFt)
}

// The clearance beats the pilot's report when this controller tells the next
// one what the aircraft is doing. One is the record the position that cleared
// it wrote down; the other has been through a radio and a transcriber.
//
// The aircraft checks in already above the terminal area, which is the case
// where this position has no climb of its own to assign and the strip is
// therefore the best thing it knows. A check-in from inside the airspace gets
// a climb, and a climb outranks both — which is the test below this one.
func TestTheHandoffCarriesTheClearedLevelRatherThanTheReportedOne(t *testing.T) {
	h, _ := checkingIn(t, cleared("1541", 23000), squawking(out(40, 45, 14000), 1541))
	require.Nil(t, departureState(t, h).Climb, "nothing here was this position's to give")

	h.World(squawking(out(40, 45, 14000), 1541))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"altitudeFt":23000`)
}

// A climb this controller issued is its own decision and outranks both.
func TestAClimbThisControllerIssuedStillOutranksTheStrip(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95,
			Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"}},
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "9000"}},
	}}
	h := working(t, departure.Dependencies{
		Model: model, Airports: airports(), Airspace: terminal(),
		Strips: cleared("1541", 23000),
	})
	h.World(squawking(out(5, 45, 3000), 1541))
	_, err := h.Pilot(context.Background(), "Ottawa departure, test one two three, two thousand climbing five thousand")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "test one two three, request niner thousand")
	require.NoError(t, err)

	h.World(squawking(out(40, 45, 9000), 1541))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"altitudeFt":9000`)
}
