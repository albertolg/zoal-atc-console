package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

func TestRadioCheckRunsEntireTowerSlice(t *testing.T) {
	h, _ := ottawa(t, judging("radio_check", 0.96, nil))
	h.Flight(contract.FlightView{
		ID: "aca123", Callsign: "Air Canada one two three", ActiveFrequencyHz: towerChannel,
	})

	result, err := h.Pilot(context.Background(), "tower, Air Canada one two three, radio check")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.RoleTower, result.Transmission.Role)
	assert.Equal(t, "Air Canada one two three, readability five.", result.Transmission.Text)
	assert.False(t, result.Transmission.RequiresReadback)
	assert.True(t, towerState(t, h).ContactEstablished)
}

func TestTowerDoesNotAddressAircraftOffFrequency(t *testing.T) {
	calls := 0
	model := contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{}, nil
	})
	h, _ := ottawa(t, model)
	h.Flight(contract.FlightView{ID: "aca123", Callsign: "ACA123"}).Tune(groundChannel)

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_on_tower_frequency", result.NoActionReason)
	assert.Zero(t, calls, "frequency gating must happen before model invocation")
}

func TestTakeoffClearanceCarriesTheRunwayAndTheFieldsWind(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{
		"runway": "25", "position": "holding short",
	}))
	h.World(at("holdshort25", true))

	result, err := h.Pilot(context.Background(), "holding short two five, ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared for takeoff.",
		result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)

	// The runway is spoken for from the moment the clearance is issued, not
	// when the readback comes back.
	standing, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	assert.Equal(t, "flight-1", standing.FlightID)
	assert.Equal(t, "departure", standing.Purpose)

	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, tower.ClearanceTakeoff, state.Clearance.Kind)
	assert.Equal(t, "25", state.Clearance.Runway)
	assert.Equal(t, "07/25", state.HoldsPavement)
}

// Surveillance shows a clear runway that has already been given to somebody who
// has not started rolling. The next departure lines up behind them and waits
// (FAA JO 7110.65 3-9-4), and the runway stays the other aircraft's.
func TestARunwayAlreadyGivenToADepartureLinesTheNextAircraftUp(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	runways.givenTo("another-flight", "07/25", "departure")
	h.World(at("holdshort25", true))

	result, err := h.Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "cleared for takeoff")
	assert.True(t, result.Transmission.RequiresReadback)
	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, tower.ClearanceLineUp, state.Clearance.Kind)
	assert.Empty(t, state.HoldsPavement, "the runway is still the other departure's")
	standing, _ := runways.held("CYOW", "07/25")
	assert.Equal(t, "another-flight", standing.FlightID)
}

// A hold on one end holds the other: they are the same pavement.
func TestTheOppositeEndIsTheSameRunway(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "07"}))
	runways.givenTo("landing-the-other-way", "25/07", "arrival")

	result, err := h.Pilot(context.Background(), "ready for departure runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway zero seven, landing traffic.",
		result.Transmission.Text)
}

func TestTrafficOnTheRunwayHoldsADepartureShort(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(withTraffic(at("holdshort25", true), "onrunway", "GABCD"))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic on the runway.",
		result.Transmission.Text)

	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "a runway nobody was cleared onto must not be reserved")
}

func TestTrafficWellClearOfTheRunwayDoesNotStopADeparture(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(withTraffic(at("holdshort25", true), "taxiwayclear", "GABCD"))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

func TestTowerWithoutRunwayAuthorityClearsNobody(t *testing.T) {
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, map[string]string{"runway": "25"}),
		Surfaces: surfaces(), Stations: stations(),
	})

	result, err := h.Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five.", result.Transmission.Text,
		"a runway this console cannot reserve gets no invented traffic to blame")
	assert.Nil(t, towerState(t, h).Clearance)
}

func TestTowerAsksWhichRunwayWhenTheFieldHasSeveral(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, nil))

	result, err := h.Pilot(context.Background(), "ready to go")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say runway.", result.Transmission.Text)
	assert.Nil(t, towerState(t, h).Clearance)
}

func TestAFieldWithOneRunwayLeavesNothingToAsk(t *testing.T) {
	h := working(t, "CYND", "CYND_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, nil),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
	})

	result, err := h.Pilot(context.Background(), "ready to go")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway zero seven")
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
	// Nothing reports this field's weather, so no wind is invented for it.
	assert.NotContains(t, result.Transmission.Text, "wind")
}

func TestTheRunwayGroundHandedOverIsRemembered(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95},
	}}
	h, _ := ottawa(t, model)

	handoff, err := h.Coordination(context.Background(), groundHandoff("25"))
	require.NoError(t, err)
	assert.Nil(t, handoff.Transmission, "coordination between controllers is not a transmission")
	assert.Equal(t, "25", towerState(t, h).ExpectedRunway)

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway two five, wind two five zero at eight, cleared for takeoff")
}

func TestLandingClearanceIsIssuedWithTheWind(t *testing.T) {
	h, runways := ottawa(t, judging("inbound_report", 0.95, map[string]string{
		"runway": "25", "position": "final", "distance_nm": "5", "request": "full_stop",
	}))
	h.World(at("fivemile25", false))

	result, err := h.Pilot(context.Background(), "five mile final runway two five, full stop")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared to land.",
		result.Transmission.Text)

	standing, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	assert.Equal(t, "arrival", standing.Purpose)
}

func TestThePilotIsClearedForWhatTheyAskedFor(t *testing.T) {
	for request, words := range map[string]string{
		"option":       "cleared for the option",
		"touch_and_go": "cleared touch and go",
		"full_stop":    "cleared to land",
	} {
		h, _ := ottawa(t, judging("inbound_report", 0.95, map[string]string{
			"runway": "25", "request": request,
		}))
		h.World(at("fivemile25", false))

		result, err := h.Pilot(context.Background(), "downwind two five")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Contains(t, result.Transmission.Text, words, "request %q", request)
	}
}

func TestAnArrivalIsToldToContinueRatherThanRefused(t *testing.T) {
	h, runways := ottawa(t, judging("inbound_report", 0.95, map[string]string{"runway": "25"}))
	runways.givenTo("departing-flight", "07/25", "departure")
	h.World(at("fivemile25", false))

	result, err := h.Pilot(context.Background(), "five mile final two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, continue, traffic departing.", result.Transmission.Text)
	assert.Nil(t, towerState(t, h).Clearance, "continue is not a clearance")
}

func TestAskingAgainRepeatsTheSameClearance(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h, _ := ottawa(t, model)

	first, err := h.Pilot(context.Background(), "ready for departure two five")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	issued := towerState(t, h).Clearance.ID

	again, err := h.Pilot(context.Background(), "confirm cleared for takeoff?")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, first.Transmission.Text, again.Transmission.Text)
	assert.Equal(t, issued, towerState(t, h).Clearance.ID, "a repeat is not a second clearance")
}

func TestNoDiagramBecomesStandBy(t *testing.T) {
	h := working(t, "CYXX", "CYXX_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, map[string]string{"runway": "25"}),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
	})

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, stand by.", result.Transmission.Text)
	assert.Equal(t, "no_diagram_for_CYXX", towerState(t, h).LastFieldIssue)
}

func TestFailedJudgementClearsNobodyOntoARunway(t *testing.T) {
	h, runways := ottawa(t, contract.LanguageModelFunc(
		func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, &assertError{}
		}))

	result, err := h.Pilot(context.Background(), "uh, tower, we're ready I think")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
}

func TestLowConfidenceClearsNobodyOntoARunway(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.4, map[string]string{"runway": "25"}))

	result, err := h.Pilot(context.Background(), "something about two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say again.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
}

type assertError struct{}

func (*assertError) Error() string { return "model unavailable" }

// Tower owns the pavement, so a pilot who names no runway gets the one the
// field is using rather than a question.
func TestAPilotWhoNamesNoRunwayGetsTheOneInUse(t *testing.T) {
	runways := newAuthority()
	using := contract.ConfigurationFunc(func(_ context.Context, airport string) (contract.RunwayInUse, bool, error) {
		assert.Equal(t, "CYOW", airport)
		return contract.RunwayInUse{Runway: "25", Flow: "WEST", Reason: "airport flow WEST"}, true, nil
	})
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, nil),
		Surfaces: surfaces(), Runways: runways, Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Field:   using,
	})
	h.World(at("holdshort25", true))

	result, err := h.Pilot(context.Background(), "ready to go")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared for takeoff.",
		result.Transmission.Text)

	standing, held := runways.held("CYOW", "07/25")
	require.True(t, held)
	assert.Equal(t, "departure", standing.Purpose)
}

// What the pilot said wins over the runway in use.
func TestTheRunwayThePilotNamesBeatsTheOneInUse(t *testing.T) {
	using := contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "25"}, true, nil
	})
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, map[string]string{"runway": "07"}),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(), Field: using,
	})

	result, err := h.Pilot(context.Background(), "ready for departure runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway zero seven, cleared for takeoff")
}

// A field with no configuration still asks.
func TestAFieldWithNoConfigurationStillAsks(t *testing.T) {
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    judging("departure_request", 0.95, nil),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{}, false, nil
		}),
	})

	result, err := h.Pilot(context.Background(), "ready to go")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say runway.", result.Transmission.Text)
}

// An arrival checking in on the approach is asking to land, whatever the model
// calls the opening.
func TestAnAirborneCheckInIsClearedToLand(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.9, map[string]string{"runway": "25"}))
	h.World(at("fivemile25", false))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, ILS two five with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "go ahead")
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared to land.",
		result.Transmission.Text)
}

// The same check-in on the ground is an opening call.
func TestACheckInOnTheGroundIsStillGoAhead(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.9, map[string]string{"runway": "07"}))
	h.World(at("holdshort07", true))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "go ahead")
}

// An airborne aircraft is not asking for a takeoff, even when the model judges
// its call a departure request.
func TestAnAirborneDepartureRequestIsAnArrival(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(at("fivemile25", false))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, ANF for runway 25")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "line up")
	assert.NotContains(t, result.Transmission.Text, "takeoff")
	assert.Equal(t, "TEST123, runway two five, wind two five zero at eight, cleared to land.",
		result.Transmission.Text)
}

// The runway Approach cleared the arrival for is the one it lands on, not the
// field's runway in use.
func TestTheRunwayApproachHandedOverIsTheOneLandedOn(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.9, map[string]string{}))
	h.World(at("fivemile25", false))
	payload, _ := json.Marshal(map[string]any{"callsign": "TEST123", "runway": "14", "approach": "ils"})
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "approach.handoff", From: contract.RoleApproach, To: contract.RoleTower, Payload: payload,
	})
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "tower, test one two three, with you on final")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway one four")
	assert.Contains(t, result.Transmission.Text, "cleared to land")
}

// The landing clearance follows a "continue" as soon as the runway is free, and
// the pilot's acknowledgement of the continue is not a call to answer.
func TestAContinuedArrivalIsClearedWhenTheRunwayIsFree(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "inbound_report", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "off_procedure", Confidence: 0.9},
	}}
	h, _ := ottawa(t, model)
	h.World(withTraffic(at("fivemile25", false), "onrunway", "JZA123"))
	result, err := h.Pilot(context.Background(), "four mile final two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "continue, traffic on the runway")
	require.NotNil(t, towerState(t, h).Continuing)

	ack, err := h.Pilot(context.Background(), "runway two five, continue approach, traffic on runway")
	require.NoError(t, err)
	assert.Nil(t, ack.Transmission, "an acknowledgement is not a call")

	still, err := h.World(withTraffic(at("fivemile25", false), "onrunway", "JZA123")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)

	freed, err := h.World(at("fivemile25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, freed.Transmission)
	assert.Contains(t, freed.Transmission.Text, "runway two five")
	assert.Contains(t, freed.Transmission.Text, "cleared to land")
	assert.Nil(t, towerState(t, h).Continuing)
}

// Still occupied on short final: the go-around, not silence.
func TestAContinuedArrivalOnShortFinalWithTheRunwayOccupiedGoesAround(t *testing.T) {
	h, _ := ottawa(t, judging("inbound_report", 0.95, map[string]string{"runway": "25"}))
	h.World(withTraffic(at("fivemile25", false), "onrunway", "JZA123"))
	_, err := h.Pilot(context.Background(), "four mile final two five")
	require.NoError(t, err)

	short, err := h.World(withTraffic(at("shortfinal25", false), "onrunway", "JZA123")).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, short.Transmission)
	assert.Contains(t, short.Transmission.Text, "go around")
}

// On the ground, holding a takeoff clearance not yet read back, a call naming
// the runway is the readback, even when the model judges it an opening call.
func TestATakeoffClearanceReadBackAsACallIsTheReadback(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "contact", Confidence: 0.85, Slots: map[string]string{"runway": "25"}},
	}}
	h, _ := ottawa(t, model)
	h.World(at("holdshort25", true))
	cleared, err := h.Pilot(context.Background(), "ready for departure two five")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")

	result, err := h.Pilot(context.Background(), "Air 4T, runway 25, test one two three")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "go ahead")
	}
	assert.True(t, towerState(t, h).Clearance.ReadBack)
}
