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
)

// decideTransmission is decide, with everything else the role says about it.
func (f *frequency) decideTransmission(id string, at time.Time, transmission contract.Transmission) {
	f.t.Helper()
	transmission.ID, transmission.Role = id, contract.RoleGround
	transmission.StationID, transmission.FrequencyHz = airtimeStation, airtimeChannel
	envelope, err := event.New(id, event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		InputEventID: id + ":input", Role: contract.RoleGround, FlightID: airtimeFlight, StationID: airtimeStation,
		Outcome: contract.Outcome{Transmission: &transmission},
	})
	require.NoError(f.t, err)
	envelope.FlightID, envelope.StationID = airtimeFlight, airtimeStation
	require.NoError(f.t, f.worker.Process(f.t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround), event.Delivery{Event: envelope}))
}

// Into Washington on 13 December a turn onto a base waited six and a half
// minutes for the channel and was said then (Approach A86). Words out of date
// when their turn comes are not said, what waits behind them is, and the role
// is told, so it can decide again.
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
