package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A taxi request naming no destination, from an aircraft already taxiing on an
// instruction it read back, keeps that instruction. It is usually a misread
// "continue taxi", and must not fall through to the departure default.
func TestAPilotAlreadyTaxiingWhoNamesNowhereKeepsTheirTaxi(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
		{Intent: "readback", Confidence: 0.92, Slots: map[string]string{}},
		{Intent: "taxi_request", Confidence: 0.9, Slots: map[string]string{}},
	}})
	h.World(at("gate12"))
	taxi, err := h.Pilot(context.Background(), "taxi runway one four")
	require.NoError(t, err)
	require.NotNil(t, taxi.Transmission)
	_, err = h.Pilot(context.Background(), "runway one four via charlie alpha, hold short one four, test one two three")
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.ReadBack)
	issued := groundState(t, h).Taxi.ID

	again, err := h.Pilot(context.Background(), "continue to taxi, test one two three")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "no new taxi for a pilot already taxiing")
	assert.Equal(t, "ground_taxi_continues", again.NoActionReason)
	assert.Equal(t, issued, groundState(t, h).Taxi.ID, "the instruction they hold stands")
}

// A flight that reports no callsign is addressed as the pilot calls themselves
// on the radio.
func TestAFlightWithNoCallsignIsAddressedAsThePilotCallsThemselves(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "radio_check", Confidence: 0.95, Slots: map[string]string{"callsign": "new zealand 1551"}},
		{Intent: "radio_check", Confidence: 0.95, Slots: map[string]string{}},
	}})
	h.Flight(contract.FlightView{ID: "flight-1", ActiveFrequencyHz: groundChannel})
	h.World(at("gate12"))

	first, err := h.Pilot(context.Background(), "ground, new zealand 1551, radio check")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	assert.Regexp(t, `^New Zealand fifteen fifty-one, `, first.Transmission.Text)

	later, err := h.Pilot(context.Background(), "radio check")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.Regexp(t, `^New Zealand fifteen fifty-one, `, later.Transmission.Text, "remembered")
}

// Once Tower has accepted the aircraft, Ground's readback reminder has nothing
// left to verify.
func TestNoReadbackReminderAfterTheAircraftIsTowers(t *testing.T) {
	h := atTheHoldShort(t)
	_, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.True(t, groundState(t, h).HandedToTower)
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)

	reminder, err := h.TimerID(context.Background(), "readback:"+state.Taxi.ID, "ground.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, reminder.Transmission)
}
