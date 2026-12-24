package delivery_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

func TestRadioCheckRunsEntireDeliverySlice(t *testing.T) {
	h := ottawa(t, judging("radio_check", 0.97, nil))
	h.Flight(contract.FlightView{
		ID: "aca123", Callsign: "Air Canada one two three", ActiveFrequencyHz: deliveryChannel,
	})

	result, err := h.Pilot(context.Background(), "delivery, Air Canada one two three, radio check")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.RoleDelivery, result.Transmission.Role)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Equal(t, "Air Canada one two three, you are readable.", result.Transmission.Text,
		"what the transcriber reported, rather than a readability nobody measured")
	assert.False(t, result.Transmission.RequiresReadback)

	state := deliveryState(t, h)
	assert.True(t, state.ContactEstablished)
	assert.Equal(t, uint64(1), state.PilotTurns)
	assert.Equal(t, "radio_check", state.LastIntent)
	assert.Nil(t, state.Clearance)
}

func TestInitialContactIsAnsweredAndRecorded(t *testing.T) {
	h := ottawa(t, judging("contact", 0.95, nil))

	result, err := h.Pilot(context.Background(), "ottawa delivery, test one two three at gate twelve")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, Delivery, go ahead.", result.Transmission.Text)
	assert.True(t, deliveryState(t, h).ContactEstablished)
}

func TestDeliveryDoesNotAddressAircraftOffFrequency(t *testing.T) {
	calls := 0
	model := contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		return contract.ModelResponse{}, nil
	})
	h := ottawa(t, model)
	h.Flight(contract.FlightView{ID: "aca123", Callsign: "ACA123"}).Tune(118800000)

	result, err := h.Pilot(context.Background(), "request clearance")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_on_delivery_frequency", result.NoActionReason)
	assert.Empty(t, result.Events)
	assert.Zero(t, calls, "frequency gating must happen before model invocation")
}

func TestIFRClearanceCarriesEveryElementItResolved(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))

	text, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to charlie yankee yankee zulu, flight level two three zero")
	assert.Equal(t, "TEST123, cleared to Toronto Lester B Pearson Intl airport, "+
		"climb and maintain flight level two three zero, "+
		"departure frequency one two eight point one seven five, "+
		"squawk "+spokenDigits(clearance.Squawk)+", altimeter two niner niner two.", text)

	assert.Equal(t, delivery.RulesIFR, clearance.Rules)
	assert.Equal(t, "CYYZ", clearance.DestinationICAO)
	assert.Equal(t, 23000, clearance.AltitudeFt)
	assert.Equal(t, departureChannel, clearance.DepartureFrequencyHz)
	assert.Len(t, clearance.Squawk, 4)
	assert.False(t, clearance.ReadBack)
}

func TestClearanceIsAClearanceAndHasToBeReadBack(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))

	result, err := h.Pilot(context.Background(), "request clearance to CYYZ at flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Empty(t, result.Timers, "the pilot is still hearing the clearance")

	delivered, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: result.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)
	require.Len(t, delivered.Timers, 1)
	assert.Equal(t, "delivery.readback_overdue", delivered.Timers[0].Kind)
	assert.False(t, delivered.Timers[0].Cancel)
}

func TestAltitudeBelowTheTransitionAltitudeIsSaidInFeet(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYND", "altitude_ft": "8000",
	}))

	text, clearance := issuedClearance(t, h, "IFR to CYND, eight thousand")
	assert.Contains(t, text, "climb and maintain eight thousand,")
	assert.Equal(t, 8000, clearance.AltitudeFt)
}

func TestFieldPublishingNoTransitionAltitudeSaysFeet(t *testing.T) {
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95, map[string]string{
			"destination_icao": "CYOW", "altitude_ft": "23000",
		}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
	})

	text, _ := issuedClearance(t, h, "IFR to CYOW, flight level two three zero")
	assert.Contains(t, text, "climb and maintain two three thousand,")
	assert.NotContains(t, text, "flight level")
	// Gatineau publishes no Departure position and nothing reports its weather.
	assert.NotContains(t, text, "departure frequency")
	assert.NotContains(t, text, "altimeter")
}

func TestClearanceAsksForTheIdentifierWhenTheDestinationIsOnlyAName(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.93, map[string]string{
		"destination": "Toronto", "altitude_ft": "23000",
	}))

	result, err := h.Pilot(context.Background(), "request IFR to Toronto")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say destination airport identifier.", result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

func TestClearanceRefusesADestinationTheDatasetDoesNotHave(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "ZZZZ", "altitude_ft": "23000",
	}))

	result, err := h.Pilot(context.Background(), "IFR to zulu zulu zulu zulu")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, Zulu Zulu Zulu Zulu is not an airport I have. "+
		"Say destination airport identifier.", result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

func TestClearanceAsksForAnAltitudeRatherThanAssigningOne(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{"destination_icao": "CYYZ"}))

	result, err := h.Pilot(context.Background(), "IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say requested altitude.", result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

func TestAnImpossibleAltitudeIsNotAssigned(t *testing.T) {
	// "flight level two three zero" transcribed as the level itself rather than
	// as feet. Two hundred and thirty feet is not a cruise altitude.
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "230",
	}))

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say requested altitude.", result.Transmission.Text)
}

func TestAskingAgainRepeatsTheSameClearance(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{
			"destination_icao": "CYYZ", "altitude_ft": "23000",
		}},
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{}},
	}}
	h := ottawa(t, model)

	first, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")

	result, err := h.Pilot(context.Background(), "say again my clearance")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, first, result.Transmission.Text)

	after := deliveryState(t, h)
	require.NotNil(t, after.Clearance)
	assert.Equal(t, clearance.ID, after.Clearance.ID, "a repeat must not issue a second clearance")
	assert.Equal(t, clearance.Squawk, after.Clearance.Squawk)
}

func TestAskingForSomewhereElseIssuesANewClearance(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{
			"destination_icao": "CYYZ", "altitude_ft": "23000",
		}},
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{
			"destination_icao": "CYND", "altitude_ft": "8000",
		}},
	}}
	h := ottawa(t, model)

	_, first := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	text, second := issuedClearance(t, h, "correction, IFR to CYND, eight thousand")

	assert.NotEqual(t, first.ID, second.ID)
	assert.Equal(t, "CYND", second.DestinationICAO)
	assert.Contains(t, text, "cleared to Gatineau-Ottawa Executive airport")
	assert.Equal(t, first.Squawk, second.Squawk, "one flight keeps one code")
}

func TestVFRDepartureGivesACodeAndApprovesNothing(t *testing.T) {
	h := ottawa(t, judging("vfr_request", 0.93, nil))

	text, clearance := issuedClearance(t, h, "test one two three, VFR to the north, request squawk")
	assert.Equal(t, "TEST123, squawk "+spokenDigits(clearance.Squawk)+
		", departure frequency one two eight point one seven five, altimeter two niner niner two.", text)
	assert.Equal(t, delivery.RulesVFR, clearance.Rules)
	assert.Zero(t, clearance.AltitudeFt)
	assert.Empty(t, clearance.DestinationICAO)
	assert.NotContains(t, text, "cleared")
}

func TestAnOldObservationIsNotReadOntoTheRadio(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95, map[string]string{
			"destination_icao": "CYYZ", "altitude_ft": "23000",
		}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt.Add(-3 * time.Hour)),
	})

	text, _ := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.NotContains(t, text, "altimeter")
}

func TestFailedJudgementBecomesSayAgainAndClearsNobody(t *testing.T) {
	h := ottawa(t, contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{}, &assertError{}
	}))

	result, err := h.Pilot(context.Background(), "cleared us to Toronto right?")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Equal(t, "TEST123, say again.", result.Transmission.Text)

	state := deliveryState(t, h)
	assert.Nil(t, state.Clearance)
	assert.Equal(t, "unknown", state.LastIntent)
}

func TestLowConfidenceJudgementClearsNobody(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.4, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))

	result, err := h.Pilot(context.Background(), "something about Toronto")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say again.", result.Transmission.Text)
	assert.Nil(t, deliveryState(t, h).Clearance)
}

func TestNoAirportRecordBecomesStandBy(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95, map[string]string{
			"destination_icao": "CYYZ", "altitude_ft": "23000",
		}),
		Stations: stations(),
	})

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Equal(t, "TEST123, stand by.", result.Transmission.Text)

	state := deliveryState(t, h)
	assert.Nil(t, state.Clearance)
	assert.Equal(t, "no_airport_source", state.LastFieldIssue)
}

// assertError is a model failure with a stable message.
type assertError struct{}

func (*assertError) Error() string { return "model unavailable" }

// A clearance issued before the simulator reported a callsign is repeated with
// the callsign in front once it has. Replaying CYYZ, the stored "Cleared to
// Montreal..." went out again with AC21 known, the runtime refused a
// transmission that named nobody, and the worker died on the same turn every
// time it came back.
func TestAClearanceIssuedBeforeTheCallsignIsRepeatedWithIt(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{
			"destination_icao": "CYYZ", "altitude_ft": "23000",
		}},
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{}},
	}}
	h := ottawa(t, model)
	h.Flight(contract.FlightView{ID: "flight-1"}).Tune(deliveryChannel)
	first, _ := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	require.True(t, strings.HasPrefix(first, "Cleared to"), first)

	h.Flight(contract.FlightView{ID: "flight-1", Callsign: "AC21"}).Tune(deliveryChannel)
	result, err := h.Pilot(context.Background(), "IFR to CYYZ ready to copy, AC21")
	require.NoError(t, err, "the runtime accepts it: it names the aircraft")
	require.NotNil(t, result.Transmission)
	assert.True(t, strings.HasPrefix(result.Transmission.Text, "AC21, cleared to"), result.Transmission.Text)
}
