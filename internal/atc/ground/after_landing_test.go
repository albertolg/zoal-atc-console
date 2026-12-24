package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// G70. Into Sydney ANZ1551 was taxiing on an instruction it had read back, was
// held for traffic and told "continue taxi", and answered "continue to taxi".
// Ground read that as a request naming nowhere, gave the departure default
// "taxi to runway three four left" to an arrival bound for gate 112, and handed
// it to Tower six seconds later. The instruction the pilot holds stands.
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

// G71. Into Sydney the flight stopped reporting a callsign after landing, and
// Ground addressed nobody: ", hold position", "Say gate.", "Continue taxi."
// The pilot said "New Zealand 1551" on every call, and that is who they are.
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

// Into Sydney Ground said "contact Tower" and then "verify taxi instructions"
// twice, about a taxi to the runway the aircraft had been handed over at.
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
