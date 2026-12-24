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

// The loop a pilot with no filed plan actually got.
//
// Delivery needs two things it cannot supply — where they are going and how
// high — and a pilot rarely says both at once. Each answer used to satisfy the
// question just asked and discard the one before it, so the console asked for a
// destination, was told one, asked for an altitude, was told one, and asked for
// the destination again. Forever.
func TestAClearanceIsAssembledOverSeveralTransmissions(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{"destination_icao": "CYYZ"}},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{"altitude_ft": "23000"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	asked, err := h.Pilot(context.Background(), "ottawa delivery, test one two three, request IFR")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Contains(t, asked.Transmission.Text, "say destination airport identifier")

	told, err := h.Pilot(context.Background(), "charlie yankee yankee zulu")
	require.NoError(t, err)
	require.NotNil(t, told.Transmission)
	assert.Contains(t, told.Transmission.Text, "say requested altitude",
		"the destination was answered, so the next question is the one still outstanding")

	cleared, err := h.Pilot(context.Background(), "flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared to Toronto Lester B Pearson Intl airport",
		"the destination given two transmissions ago was thrown away")
	assert.Contains(t, cleared.Transmission.Text, "climb and maintain flight level two three zero")

	state := deliveryState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, "CYYZ", state.Clearance.DestinationICAO)
	assert.Equal(t, 23000, state.Clearance.AltitudeFt)
	assert.Equal(t, delivery.SourceSpoken, state.Clearance.DestinationFrom, "nothing here was read off a strip")
	assert.Nil(t, state.Requested, "issuing the clearance ends the request that produced it")
}

// The same conversation the other way round. Which question is asked first is
// whichever the pilot has not answered, not a fixed order.
func TestTheAltitudeCanBeAnsweredBeforeTheDestination(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "8000"}},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{"destination_icao": "CYND"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	asked, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, eight thousand")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Contains(t, asked.Transmission.Text, "say destination airport identifier")

	cleared, err := h.Pilot(context.Background(), "charlie yankee november delta")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared to Gatineau-Ottawa Executive airport")
	assert.Contains(t, cleared.Transmission.Text, "climb and maintain eight thousand")
}

// An identifier this dataset does not have costs the pilot the answer to that
// question and nothing else. The altitude they gave in the same breath stands.
func TestAnUnplaceableDestinationDoesNotCostThemTheAltitude(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{
			"destination_icao": "ZZZZ", "altitude_ft": "12000",
		}},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{"destination_icao": "CYND"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	refused, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to zulu zulu zulu zulu, one two thousand")
	require.NoError(t, err)
	require.NotNil(t, refused.Transmission)
	assert.Contains(t, refused.Transmission.Text, "is not an airport I have")

	cleared, err := h.Pilot(context.Background(), "charlie yankee november delta")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared to Gatineau-Ottawa Executive airport")
	assert.Contains(t, cleared.Transmission.Text, "climb and maintain one two thousand",
		"the level was said once and should not have to be said again")
}

// What they say now still beats what they said a moment ago. A pilot who
// changes their mind mid-negotiation gets the clearance they asked for last.
func TestANewAnswerReplacesTheOneBeforeIt(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{"destination_icao": "CYYZ"}},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{
			"destination_icao": "CYND", "altitude_ft": "8000",
		}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	_, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to charlie yankee yankee zulu")
	require.NoError(t, err)

	_, clearance := issuedClearance(t, h, "correction, charlie yankee november delta, eight thousand")
	assert.Equal(t, "CYND", clearance.DestinationICAO)
	assert.Equal(t, 8000, clearance.AltitudeFt)
}

// A request the pilot stopped answering is not an answer to a question asked
// now. Delivery asks again rather than clearing them somewhere they named
// before they went away.
func TestARequestNobodyFinishedGoesStale(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95, Slots: map[string]string{"destination_icao": "CYYZ"}},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{"altitude_ft": "23000"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	asked, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to charlie yankee yankee zulu")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Contains(t, asked.Transmission.Text, "say requested altitude")

	h.Advance(30 * time.Minute)

	late, err := h.Pilot(context.Background(), "flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, late.Transmission)
	assert.Contains(t, late.Transmission.Text, "say again",
		"a destination from half an hour ago is not an answer to a question asked now")

	state := deliveryState(t, h)
	assert.Nil(t, state.Clearance, "nobody was cleared anywhere off a stale request")
}

// An answer with no question behind it is a fragment of something this
// controller never heard the start of. Guessing which clearance it belongs to
// is how an aircraft is cleared somewhere nobody asked for.
func TestAnAnswerToNothingIsNotAClearanceRequest(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("clearance_detail", 0.95, map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "charlie yankee yankee zulu, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say again")
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)

	state := deliveryState(t, h)
	assert.Nil(t, state.Clearance)
	assert.Nil(t, state.Requested, "nothing was negotiated, so there is nothing to remember")
}

// The strip is not something the pilot said. A destination that came off a
// filed plan is read again on every turn rather than written into the request,
// so the clearance still records that the limit was filed rather than spoken.
func TestAFiledElementIsNotRememberedAsSomethingThePilotSaid(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "clearance_request", Confidence: 0.95},
		{Intent: "clearance_detail", Confidence: 0.92, Slots: map[string]string{"altitude_ft": "23000"}},
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt),
		Plans:   filed(contract.FlightPlan{Destination: "CYYZ"}),
	})

	asked, err := h.Pilot(context.Background(), "delivery, test one two three, request IFR")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Contains(t, asked.Transmission.Text, "say requested altitude",
		"the strip answered where they are going, so only the level is outstanding")

	noted := deliveryState(t, h)
	require.NotNil(t, noted.Requested)
	assert.Empty(t, noted.Requested.DestinationICAO, "the pilot has not said a destination")

	_, clearance := issuedClearance(t, h, "flight level two three zero")
	assert.Equal(t, "CYYZ", clearance.DestinationICAO)
	assert.Equal(t, delivery.SourceFiled, clearance.DestinationFrom,
		"the limit came off the strip, and the clearance says which elements did")
}
