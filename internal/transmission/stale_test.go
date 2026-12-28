package transmission_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// decideTransmission is decide, with everything else the role says about it.
func (f *frequency) decideTransmission(id string, at time.Time, transmission contract.Transmission) {
	f.t.Helper()
	f.decideFor(airtimeFlight, id, at, transmission)
}

// decideFor is decideTransmission to a named aircraft.
func (f *frequency) decideFor(flightID, id string, at time.Time, transmission contract.Transmission) {
	f.t.Helper()
	transmission.ID, transmission.Role = id, contract.RoleGround
	transmission.StationID, transmission.FrequencyHz = airtimeStation, airtimeChannel
	envelope, err := event.New(id, event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		InputEventID: id + ":input", Role: contract.RoleGround, FlightID: flightID, StationID: airtimeStation,
		Outcome: contract.Outcome{Transmission: &transmission},
	})
	require.NoError(f.t, err)
	envelope.FlightID, envelope.StationID = flightID, airtimeStation
	require.NoError(f.t, f.worker.Process(f.t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround), event.Delivery{Event: envelope}))
}

// Words out of date when their turn comes are not said, what waits behind them
// is, and the role is told, so it can decide again.
func TestWordsOutOfDateAreNotSaidAndTheRoleIsTold(t *testing.T) {
	f := newFrequency(t)
	f.decideTransmission("vector", f.now.Add(-2*time.Minute), contract.Transmission{
		Category: contract.CategoryInstruction, Text: "TEST123, turn left heading one two zero.",
		StaleAt: f.now.Add(-time.Minute),
	})
	f.decideTransmission("fresh", f.now, contract.Transmission{
		Category: contract.CategoryInstruction, Text: "TEST123, turn left heading zero nine five.",
		StaleAt: f.now.Add(time.Minute),
	})
	assert.Equal(t, []string{"TEST123, turn left heading zero nine five."}, f.spoken())

	stream := atcruntime.InputStreamFor(contract.RoleGround, airtimeFlight)
	require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, "stale-test"))
	told, err := f.streams.ReadNew(t.Context(), stream, "stale-test", "reader", 8, 50*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, told, 1)
	var input contract.Input
	require.NoError(t, json.Unmarshal(told[0].Event.Payload, &input))
	require.NotNil(t, input.Delivery)
	assert.Equal(t, contract.DeliveryResult{TransmissionID: "vector", Reason: contract.DeliveryStale}, *input.Delivery)
}

// An instruction for separation that goes out of date while a pilot is talking
// goes back to its role then, not when the channel is free.
func TestASeparationInstructionOutOfDateIsToldWhileTheChannelIsBusy(t *testing.T) {
	occupancy := redisstore.NewOccupancyStore(sharedRedis(t))
	at := time.Now().UTC().Truncate(time.Millisecond)
	f := newFrequency(t, func(cfg *transmission.WorkerConfig) {
		cfg.Occupancy, cfg.Now = occupancy, func() time.Time { return at }
	})
	require.NoError(t, occupancy.Occupy(t.Context(), airtimeChannel, channel.Site{}, channel.PilotHolder("pilot"), at.Add(time.Hour)))
	climb := climbForTraffic
	climb.StaleAt = at.Add(45 * time.Second)
	f.decideFor("another", "routine", at.Add(-time.Second), contract.Transmission{Category: contract.CategoryInstruction, Text: "routine"})
	f.decideTransmission("climb", at, climb)
	at = at.Add(46 * time.Second)
	f.decideFor("another", "more", at, contract.Transmission{Category: contract.CategoryInstruction, Text: "more"})

	assert.Empty(t, f.spoken())
	stream := atcruntime.InputStreamFor(contract.RoleGround, airtimeFlight)
	require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, "stale-test"))
	told, err := f.streams.ReadNew(t.Context(), stream, "stale-test", "reader", 8, 50*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, told, 1)
	var input contract.Input
	require.NoError(t, json.Unmarshal(told[0].Event.Payload, &input))
	assert.Equal(t, contract.DeliveryResult{TransmissionID: "climb", Reason: contract.DeliveryStale}, *input.Delivery)
}

// A vector worked out again because the last went stale keeps that one's place
// in line; traffic called to an AI aircraft waits for every instruction.
func TestTheQueueKeepsAPlaceAndPutsAdvisoriesLast(t *testing.T) {
	f := newFrequency(t)
	held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	f.decideTransmission("first", f.now.Add(10*time.Second), contract.Transmission{Category: contract.CategoryInstruction, Text: "first"})
	f.decideTransmission("owed", f.now.Add(20*time.Second), contract.Transmission{
		Category: contract.CategoryInstruction, Text: "owed", OwedSince: f.now,
	})
	require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-b"))
	f.decideTransmission("last", f.now.Add(30*time.Second), contract.Transmission{Category: contract.CategoryInstruction, Text: "last"})
	assert.Equal(t, []string{"owed", "first", "last"}, f.spoken())
}

// A routine call out of date is dropped, and its role told, when the line
// reaches it and not before. Every role puts reminders in line that rely on it,
// some already out of date, to learn that what they stand behind has had its turn.
func TestARoutineCallOutOfDateKeepsItsTurn(t *testing.T) {
	occupancy := redisstore.NewOccupancyStore(sharedRedis(t))
	f := newFrequency(t, func(cfg *transmission.WorkerConfig) { cfg.Occupancy = occupancy })
	pilot := channel.PilotHolder("pilot")
	require.NoError(t, occupancy.Occupy(t.Context(), airtimeChannel, channel.Site{}, pilot, f.now.Add(time.Hour)))
	f.decideTransmission("clearance", f.now.Add(-2*time.Minute), contract.Transmission{Category: contract.CategoryInstruction, Text: "clearance"})
	f.decideTransmission("marker", f.now.Add(-time.Minute), contract.Transmission{
		Category: contract.CategoryInstruction, Text: "marker", StaleAt: f.now.Add(-time.Minute),
	})
	assert.Empty(t, f.spoken())
	assert.Empty(t, told(t, f.streams, airtimeFlight), "the clearance has not had its turn")

	require.NoError(t, occupancy.Release(t.Context(), airtimeChannel, pilot))
	f.decideTransmission("next", f.now, contract.Transmission{Category: contract.CategoryInstruction, Text: "next"})
	assert.Equal(t, []string{"clearance"}, f.spoken())
	inputs := told(t, f.streams, airtimeFlight)
	require.Len(t, inputs, 1)
	assert.Equal(t, contract.DeliveryResult{TransmissionID: "marker", Reason: contract.DeliveryStale}, *inputs[0].Delivery)
}
