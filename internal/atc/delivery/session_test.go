package delivery_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A flight ID comes from the plugin installation, so the runtime sees a later
// flight by the same simulator as the same aggregate. These are the ways
// Delivery notices that the flight has changed.

// filing is a flight-plan source a test can change under the controller, the
// way a pilot loading a new SimBrief plan changes it under a live one.
type filing struct {
	plan atomic.Pointer[contract.FlightPlan]
}

func (f *filing) FlightPlan(context.Context, string) (contract.FlightPlan, bool, error) {
	plan := f.plan.Load()
	if plan == nil {
		return contract.FlightPlan{}, false, nil
	}
	return *plan, true, nil
}

func (f *filing) file(plan contract.FlightPlan) { f.plan.Store(&plan) }
func (f *filing) lose()                         { f.plan.Store(nil) }

// retiredFor is why the controller ended a session on this turn, read from its
// own record rather than inferred from what it stopped remembering.
func retiredFor(t *testing.T, result atcruntime.Result) string {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.session_ended" {
			continue
		}
		var payload struct {
			Reason string `json:"reason"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Reason
	}
	return ""
}

// clearedAtOttawa issues one clearance and hands back the harness holding it.
func clearedAtOttawa(t *testing.T, model contract.LanguageModel, plans contract.FlightPlans) (*scenario.Harness, delivery.Clearance) {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: plans,
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	return h, clearance
}

func requestingCYYZ() judgementStub {
	return judgementStub{Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}}
}

// The pilot can end the session outright. The other ways are inferred from
// evidence.
func TestThePilotCanEndTheSessionThemselves(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ()}}
	h, _ := clearedAtOttawa(t, model, nothingFiled())

	result, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Equal(t, "pilot_ended", retiredFor(t, result))
	assert.Nil(t, result.Transmission, "ending a flight is not something to say on the radio")
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// Ending the session needs no clearance in force and no time to have passed.
func TestThePilotEndingTheSessionNeedsNoOtherEvidence(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "radio_check", Confidence: 0.95}}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})
	_, err := h.Pilot(context.Background(), "delivery, how do you read")
	require.NoError(t, err)
	require.True(t, deliveryState(t, h).ContactEstablished)

	result, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Equal(t, "pilot_ended", retiredFor(t, result))
	assert.False(t, deliveryState(t, h).ContactEstablished)
}

// A position report alone ends nothing.
func TestAnOrdinaryPositionReportEndsNothing(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, nothingFiled())

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, first.ID, state.Clearance.ID)
}

// A new callsign means a different aircraft, and whatever was outstanding
// belonged to the last one.
func TestANewCallsignEndsTheSession(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, nothingFiled())
	require.NotEmpty(t, first.Squawk)

	h.Flight(contract.FlightView{ID: "flight-1", Callsign: "OTHER99", ActiveFrequencyHz: deliveryChannel})
	result, err := h.Pilot(context.Background(), "delivery, other niner niner, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	assert.Equal(t, "callsign_changed", retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.NotEqual(t, first.ID, state.Clearance.ID,
		"the new aircraft was answered with the last one's clearance")
	assert.Equal(t, "OTHER99", state.Callsign)
}

// Filing a new plan starts a new flight.
func TestANewFiledPlanEndsTheSession(t *testing.T) {
	plans := &filing{}
	plans.file(contract.FlightPlan{Callsign: "TEST123", Origin: "CYOW", Destination: "CYYZ", CruiseAltitudeFt: 23000})

	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, _ := clearedAtOttawa(t, model, plans)

	plans.file(contract.FlightPlan{Callsign: "TEST123", Origin: "CYOW", Destination: "CYND", CruiseAltitudeFt: 8000})
	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	assert.Equal(t, "flight_plan_changed", retiredFor(t, result))
}

// A plan fetched again unchanged is the same plan, and keeps the clearance.
func TestAnUnchangedPlanKeepsTheSession(t *testing.T) {
	plan := contract.FlightPlan{Callsign: "TEST123", Origin: "CYOW", Destination: "CYYZ",
		CruiseAltitudeFt: 23000, Route: "DCT PLYMH V300 KEDAK"}
	plans := &filing{}
	plans.file(plan)

	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, plans)

	plans.file(plan)
	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	assert.Empty(t, retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, first.ID, state.Clearance.ID, "the same clearance should still be in force")
}

// A missing plan is a failed fetch, not a pilot who changed their mind, so the
// clearance is kept until the plan comes back.
func TestAPlanThatGoesMissingKeepsTheSession(t *testing.T) {
	plans := &filing{}
	plans.file(contract.FlightPlan{Callsign: "TEST123", Origin: "CYOW", Destination: "CYYZ", CruiseAltitudeFt: 23000})

	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, plans)

	plans.lose()
	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	assert.Empty(t, retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, first.ID, state.Clearance.ID)
}

// A session with no transmissions for long enough ends.
func TestASessionNobodySpokeOnGoesQuiet(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, nothingFiled())

	h.Advance(5 * time.Hour)
	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	assert.Equal(t, "gone_quiet", retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.NotEqual(t, first.ID, state.Clearance.ID)
}

// A pause within one departure is not a new flight. A pilot who waits an hour
// after copying a clearance still holds it.
func TestAPauseInsideOneDepartureIsNotANewFlight(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, nothingFiled())

	h.Advance(time.Hour)
	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	assert.Empty(t, retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, first.ID, state.Clearance.ID,
		"the clearance the pilot copied an hour ago is still theirs")
}

// A timer from an ended session names the same aggregate as the flight that
// replaced it, and must not remind that flight.
func TestAStaleTimerCannotRemindAgainstANewSession(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ()}}
	h, _ := clearedAtOttawa(t, model, nothingFiled())

	h.Advance(5 * time.Hour)
	result, err := h.Timer(context.Background(), "delivery.readback_overdue")
	require.NoError(t, err)
	assert.Equal(t, "gone_quiet", retiredFor(t, result))
	assert.Nil(t, result.Transmission, "yesterday's clearance was read back at today's pilot")
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// A controller that has decided nothing for a flight has no session to end, and
// records none.
func TestAControllerThatDecidedNothingRetiresNothing(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("radio_check", 0.95, nil),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})
	h.Advance(9 * time.Hour)

	result, err := h.Pilot(context.Background(), "delivery, how do you read")
	require.NoError(t, err)
	assert.Empty(t, retiredFor(t, result))
}

// The turn that ends a session is still answered, as the first turn of the new
// one.
func TestTheTurnThatRetiresASessionIsStillAnswered(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ(), requestingCYYZ()}}
	h, _ := clearedAtOttawa(t, model, nothingFiled())

	h.Advance(5 * time.Hour)
	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared to Toronto Lester B Pearson Intl airport")
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}

// Silence while the aircraft is airborne on its clearance is not a new flight.
// Ending the session would take down the strip that later positions, the
// arrival ones included, still need.
func TestALongFlightIsNotRetiredForBeingQuietInTheAir(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ()}}
	h, first := clearedAtOttawa(t, model, nothingFiled())

	h.Advance(5 * time.Hour)
	h.World(contract.WorldView{ObservedAt: harnessStart.Add(5 * time.Hour), Ownship: contract.AircraftState{
		LatitudeDeg: 44.2, LongitudeDeg: -78.1, AltitudeFtMSL: 40000, OnGround: false,
	}})
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, retiredFor(t, result))

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance, "still cleared, four hours into the flight")
	assert.Equal(t, first.ID, state.Clearance.ID)

	// On the ground again, the silence counts.
	h.World(contract.WorldView{ObservedAt: harnessStart.Add(5 * time.Hour), Ownship: contract.AircraftState{
		LatitudeDeg: 43.68, LongitudeDeg: -79.63, AltitudeFtMSL: 569, OnGround: true,
	}})
	result, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "gone_quiet", retiredFor(t, result))
}

// harnessStart is the clock the scenario harness starts on.
var harnessStart = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
