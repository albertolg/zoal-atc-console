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

// A pilot who filed a plan has already said where they are going, and is not
// asked again.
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

// The filed cruise level counts as the level the pilot asked for.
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

// What the pilot says now beats what they filed.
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

// A pilot who filed nothing is asked for what is missing.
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

// The flight-plan port is optional, and without one the pilot is asked.
func TestWithNoPlanSourceNothingChanges(t *testing.T) {
	h := ottawa(t, judging("clearance_request", 0.95, map[string]string{"altitude_ft": "23000"}))

	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say destination")
}

// A plan filed to an airport the dataset does not have is not used as the
// limit. The pilot is asked instead.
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

// The readback window opens when playback is confirmed, the first moment the
// pilot can respond. Deciding and speaking a clearance can take most of the
// window if it is counted from the decision.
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

// An input without the decision time falls back to when it happened. A zero
// deadline would fire for every flight as soon as it was published.
func TestAnInputWithNoDecisionClockFallsBackToWhenItHappened(t *testing.T) {
	at := time.Now().UTC()
	assert.Equal(t, at, (&contract.Input{OccurredAt: at}).Since())

	decided := at.Add(time.Minute)
	assert.Equal(t, decided, (&contract.Input{OccurredAt: at, ReceivedAt: decided}).Since())
}
