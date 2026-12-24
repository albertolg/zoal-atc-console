package delivery_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// filed is what this flight filed, the way a controller finds it on the strip.
func filed(plan contract.FlightPlan) contract.FlightPlans {
	return contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return plan, true, nil
	})
}

func nothingFiled() contract.FlightPlans {
	return contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{}, false, nil
	})
}

// A pilot who filed a plan has already said where they are going, in writing.
// Asking them again is the console admitting it did not look at the strip.
func TestAFiledDestinationIsTheClearanceLimit(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("clearance_request", 0.95, map[string]string{"altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ", Route: "DCT PLYMH V300 KEDAK"}),
	})

	text, clearance := issuedClearance(t, h, "delivery, test one two three, IFR, flight level two three zero")
	assert.Contains(t, text, "cleared to Toronto Lester B Pearson Intl airport as filed")
	assert.Equal(t, "CYYZ", clearance.DestinationICAO)
	assert.Equal(t, delivery.SourceFiled, clearance.DestinationFrom,
		"the limit came off the strip, and the clearance says which elements did")
}

// The level they filed is still the level they asked for. They asked in
// advance, which is what filing is.
func TestAFiledCruiseIsAnAltitudeTheyAskedFor(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("clearance_request", 0.95, map[string]string{"destination_icao": "CYYZ"}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ", CruiseAltitudeFt: 23000}),
	})

	text, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to charlie yankee yankee zulu")
	assert.Contains(t, text, "climb and maintain flight level two three zero")
	assert.Equal(t, 23000, clearance.AltitudeFt)
	assert.Equal(t, delivery.SourceFiled, clearance.AltitudeFrom)
}

// What the pilot says now beats what they filed earlier. A plan is an
// intention; the radio is the intention they have at the moment of asking.
func TestWhatThePilotSaysNowBeatsWhatTheyFiled(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95, map[string]string{
			"destination_icao": "CYND", "altitude_ft": "8000",
		}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ", CruiseAltitudeFt: 23000}),
	})

	_, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to charlie yankee november delta, eight thousand")
	assert.Equal(t, "CYND", clearance.DestinationICAO)
	assert.Equal(t, 8000, clearance.AltitudeFt)
	assert.Equal(t, delivery.SourceSpoken, clearance.DestinationFrom, "nothing here was read off a strip")
	assert.Equal(t, delivery.SourceSpoken, clearance.AltitudeFrom)
}

// Most pilots in a simulator have filed nothing, and a controller has to work
// them anyway. The question is asked, exactly as it always was.
func TestAPilotWhoFiledNothingIsStillAsked(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("clearance_request", 0.95, map[string]string{"altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say destination")
}

// A console with no flight-plan source behaves the way it always did. The port
// being absent is a deployment, not a fault.
func TestWithNoPlanSourceNothingChanges(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{"altitude_ft": "23000"}))

	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say destination")
}

// Filed for a field this dataset has never heard of. Asking is better than
// clearing an aircraft to a place the console cannot put on a map.
func TestAPlanFiledToNowhereIsNotAClearanceLimit(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("clearance_request", 0.95, map[string]string{"altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "ZZZZ"}),
	})

	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say destination")
}

// The clearance a pilot never got time to read back.
//
// The controller took 12.6 seconds to decide the live turn and the radio took
// another 11.2 seconds to synthesize and play it. The old 30-second deadline
// began at decision time, leaving the pilot 6.8 seconds after the clearance
// ended. Playback confirmation is the first moment the pilot can respond.
func TestAReadbackWindowOpensWhenTheClearanceFinishesPlaying(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "23000",
	}))

	spoke := time.Now().UTC().Add(-24 * time.Second)
	decided := time.Now().UTC()

	result, err := h.Execute(context.Background(), contract.Input{
		EventID: "late:transcript", Kind: contract.InputPilotTranscript,
		OccurredAt: spoke, ReceivedAt: decided,
		Flight:  contract.FlightView{ID: "flight-1", ActiveFrequencyHz: deliveryChannel},
		Station: contract.StationView{ID: "CYOW_DEL", Facility: "CYOW", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
		Transcript: &contract.Transcript{
			Text:       "delivery, test one two three, IFR to charlie yankee yankee zulu, flight level two three zero",
			Confidence: 0.95, TurnID: "late",
		},
	})
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "the clearance itself")
	assert.Empty(t, result.Timers,
		"no response window exists while the clearance is still being delivered")

	playbackFinished := decided.Add(11 * time.Second)
	delivered, err := h.Execute(context.Background(), contract.Input{
		EventID: "late:delivered", Kind: contract.InputDeliveryResult,
		OccurredAt: playbackFinished, ReceivedAt: playbackFinished,
		Flight:   contract.FlightView{ID: "flight-1", ActiveFrequencyHz: deliveryChannel},
		Station:  contract.StationView{ID: "CYOW_DEL", Facility: "CYOW", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
		Delivery: &contract.DeliveryResult{TransmissionID: result.Transmission.ID, Delivered: true},
	})
	require.NoError(t, err)
	require.Len(t, delivered.Timers, 1)
	assert.WithinDuration(t, playbackFinished.Add(readbackWindow),
		delivered.Timers[0].Deadline, time.Millisecond)
}

// An input from a console that predates the field keeps the old behaviour
// rather than getting a zero deadline, which would fire for every flight at
// once the moment it was published.
func TestAnInputWithNoDecisionClockFallsBackToWhenItHappened(t *testing.T) {
	at := time.Now().UTC()
	assert.Equal(t, at, (&contract.Input{OccurredAt: at}).Since())

	decided := at.Add(time.Minute)
	assert.Equal(t, decided, (&contract.Input{OccurredAt: at, ReceivedAt: decided}).Since())
}
