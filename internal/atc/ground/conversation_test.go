package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestGroundAssemblesATaxiRequestOverSeveralTransmissions(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"origin": "gate 12"}},
		{Intent: "taxi_detail", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
	}}
	h := complexGround(t, model)
	h.World(at("offfield"))

	asked, err := h.Pilot(context.Background(), "Ground, Test one two three, Gate twelve, ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Equal(t, "TEST123, say destination.", asked.Transmission.Text)
	pending := groundState(t, h).TaxiConversation
	require.NotNil(t, pending)
	assert.True(t, pending.Requested)
	assert.Equal(t, "gate 12", pending.Origin)
	assert.Equal(t, "destination", pending.Needed)

	issued, err := h.Pilot(context.Background(), "Runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	assert.Equal(t,
		"TEST123, taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.",
		issued.Transmission.Text)
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Nil(t, state.TaxiConversation, "issuing taxi ends the request that produced it")
}

func TestOpeningPositionCanSupplyALaterExplicitTaxiRequest(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95, Slots: map[string]string{"origin": "gate 12"}},
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
	}}
	h := complexGround(t, model)
	h.World(at("offfield"))

	_, err := h.Pilot(context.Background(), "Ground, Test one two three at Gate twelve")
	require.NoError(t, err)
	remembered := groundState(t, h).TaxiConversation
	require.NotNil(t, remembered)
	assert.False(t, remembered.Requested, "a position report is not movement authority")

	issued, err := h.Pilot(context.Background(), "Test one two three, ready to taxi Runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	assert.Contains(t, issued.Transmission.Text, "taxi to runway zero seven")
	assert.NotNil(t, groundState(t, h).Taxi)
}

func TestBareTaxiDetailNeedsAnOpenRequestAndExpires(t *testing.T) {
	t.Run("no request", func(t *testing.T) {
		h := complexGround(t, judging("taxi_detail", 0.95, map[string]string{"origin": "gate 12"}))
		result, err := h.Pilot(context.Background(), "Gate twelve")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
		assert.Nil(t, groundState(t, h).Taxi)
	})

	t.Run("expired request", func(t *testing.T) {
		model := &speaking{turns: []judgementStub{
			{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
			{Intent: "taxi_detail", Confidence: 0.95, Slots: map[string]string{"origin": "gate 12"}},
		}}
		h := complexGround(t, model)
		h.World(at("offfield"))
		_, err := h.Pilot(context.Background(), "ready to taxi Runway zero seven")
		require.NoError(t, err)
		h.Advance(6 * time.Minute)

		result, err := h.Pilot(context.Background(), "Gate twelve")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
		assert.Nil(t, groundState(t, h).Taxi)
	})
}

func TestNewestTaxiDetailReplacesEarlierPilotValue(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "taxi_detail", Confidence: 0.95, Slots: map[string]string{
			"destination": "runway 25", "origin": "gate 12",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("offfield"))
	_, err := h.Pilot(context.Background(), "ready to taxi Runway zero seven")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "Correction, Runway two five, from Gate twelve")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to runway two five")
	assert.Equal(t, "25", groundState(t, h).Taxi.Destination)
}

func TestGroundAnswersQuestionsOnlyFromItsIssuedInstruction(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "question", Confidence: 0.95, Slots: map[string]string{"element": "route"}},
		{Intent: "question", Confidence: 0.95},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	issued, err := h.Pilot(context.Background(), "taxi Runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)

	route, err := h.Pilot(context.Background(), "Say the taxi route again")
	require.NoError(t, err)
	require.NotNil(t, route.Transmission)
	assert.Equal(t, "TEST123, taxi route is Charlie, Alpha.", route.Transmission.Text)
	assert.Equal(t, contract.CategoryAdvisory, route.Transmission.Category)

	repeated, err := h.Pilot(context.Background(), "Say again")
	require.NoError(t, err)
	require.NotNil(t, repeated.Transmission)
	assert.Equal(t, issued.Transmission.Text, repeated.Transmission.Text)
	assert.Equal(t, issued.Transmission.ID, groundState(t, h).Taxi.ID,
		"a repeat is the stored instruction, not a replacement transaction")
}

func TestQuestionWithoutAnInstructionDoesNotInventOne(t *testing.T) {
	h := complexGround(t, judging("question", 0.95, nil))
	result, err := h.Pilot(context.Background(), "Say taxi instructions again")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, no taxi instruction issued.", result.Transmission.Text)
	assert.Nil(t, groundState(t, h).Taxi)
}

func TestAcknowledgementIsSilentAndNeverBecomesAReadback(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "acknowledgement", Confidence: 0.98},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi Runway zero seven")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "Roger, thanks")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "ground_pilot_acknowledged", result.NoActionReason)
	assert.Empty(t, result.Timers, "an acknowledgement cannot cancel the readback reminder")
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.False(t, state.Taxi.ReadBack)
}

func TestUnableDoesNotAmendOrWithdrawAuthority(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "unable", Confidence: 0.96, Slots: map[string]string{"element": "route"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi Runway zero seven")
	require.NoError(t, err)
	before := *groundState(t, h).Taxi

	result, err := h.Pilot(context.Background(), "Unable that route")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, say intentions.", result.Transmission.Text)
	after := groundState(t, h).Taxi
	require.NotNil(t, after)
	assert.Equal(t, before, *after)
	assert.Empty(t, result.Timers)
}
