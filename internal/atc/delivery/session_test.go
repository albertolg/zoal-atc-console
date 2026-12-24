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

// A flight ID comes from the plugin installation, so the same simulator
// reconnecting tomorrow is the same aggregate to the runtime. These are the
// three ways Delivery notices on its own that it is not the same flight.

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

// The pilot saying so is the only one of the four that is not an inference. The
// other three are this controller working out from evidence that the flight
// changed; this is being told.
func TestThePilotCanEndTheSessionThemselves(t *testing.T) {
	model := &speaking{turns: []judgementStub{requestingCYYZ()}}
	h, _ := clearedAtOttawa(t, model, nothingFiled())

	result, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Equal(t, "pilot_ended", retiredFor(t, result))
	assert.Nil(t, result.Transmission, "ending a flight is not something to say on the radio")
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// It needs no clearance in force and no time to have passed. A pilot who has
// finished flying is not addressing Delivery, they are closing the aeroplane.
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

// An aircraft merely moving is still an aircraft merely moving.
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

// A different aircraft is answering to this installation. Whatever was
// outstanding belonged to the last one.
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

// A pilot who files a plan has said in writing where they are going next.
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

// A plan refetched unchanged is the same plan. A SimBrief refresh that changed
// nothing must not throw away a clearance the pilot has already copied.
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

// A plan that has gone missing is a fetch that failed, not a pilot who changed
// their mind. Losing a live clearance because a web service was slow would be
// worse than carrying the fingerprint until it comes back.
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

// Nobody has said anything for long enough that whatever was outstanding is not
// outstanding any more.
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

// A pause inside one departure is not a new flight. A pilot who copies a
// clearance and sits for an hour still holds it.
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

// A timer from a retired session names the same aggregate as the flight that
// replaced it. It must not remind anybody about a clearance from another
// journey.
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

// A controller that has decided nothing has nothing to be wrong about, and must
// not fill the journal with retirements of flights it never worked.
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

// Retiring is not the same as answering. The transmission the pilot gets is the
// one their words deserved, decided against a controller that has forgotten the
// last flight rather than one that is still arguing with it.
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

// AC21 was cleared at Toronto for Los Angeles and not heard on this frequency
// again: four hours later, at FL400 over Nevada, Delivery retired the session
// and took the strip down, and Los Angeles Center had no arrival to clear it
// on. Silence while the aircraft is flying its clearance is not a new flight.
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

	// On the ground again the silence counts, as it did before.
	h.World(contract.WorldView{ObservedAt: harnessStart.Add(5 * time.Hour), Ownship: contract.AircraftState{
		LatitudeDeg: 43.68, LongitudeDeg: -79.63, AltitudeFtMSL: 569, OnGround: true,
	}})
	result, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "gone_quiet", retiredFor(t, result))
}

// harnessStart is the clock the scenario harness starts on.
var harnessStart = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
