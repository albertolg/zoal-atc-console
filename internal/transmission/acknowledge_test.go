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
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// How a transmission the cockpit answered for went is told to the controller
// that spoke, by its own transmission, with a reason it can read: a clearance
// that failed to play and one that was heard are the difference between a
// pilot who was told and one who was not.
func TestTheControllerIsToldWhetherItWasHeard(t *testing.T) {
	for name, tc := range map[string]struct {
		answer gateway.DeliveryResult
		want   contract.DeliveryResult
	}{
		"heard": {gateway.DeliveryResult{OK: true, SpeechAPICalled: true, EstimatedDurationMS: 1800},
			contract.DeliveryResult{TransmissionID: "taxi-1", Delivered: true}},
		"no voice in the cockpit": {gateway.DeliveryResult{},
			contract.DeliveryResult{TransmissionID: "taxi-1", Reason: "aircraft_speech_unavailable"}},
		"failed to play": {gateway.DeliveryResult{SpeechAPICalled: true, AckBasis: "playback_error"},
			contract.DeliveryResult{TransmissionID: "taxi-1", Reason: "aircraft_reported_failure:playback_error"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, streams := tapped(t, nil)
			f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
			sent := heardBy(t, f.streams, airtimeFlight)
			require.Len(t, sent, 1)
			tc.answer.FlightID, tc.answer.Generation = airtimeFlight, sent[0].Generation
			envelope, err := event.New("answer", event.TypeDeliveryResult, f.now, tc.answer)
			require.NoError(t, err)
			streams.acked = nil

			require.NoError(t, f.worker.Acknowledge(t.Context(), []event.Delivery{{EntryID: "9-0", Event: envelope}}))

			inputs := told(t, f.streams, airtimeFlight)
			require.Len(t, inputs, 1)
			assert.Equal(t, contract.InputDeliveryResult, inputs[0].Kind)
			require.NotNil(t, inputs[0].Delivery)
			assert.Equal(t, tc.want, *inputs[0].Delivery)
			assert.Equal(t, airtimeStation, inputs[0].Station.ID)
			assert.Equal(t, "TEST123", inputs[0].Flight.Callsign)
			assert.True(t, inputs[0].OccurredAt.Equal(f.now), "an answer with no time of its own is timed here")
			assert.Equal(t, []string{"9-0"}, streams.acked)
		})
	}
}

// An answer that belongs to no transmission this console knows is let past
// and nobody is told: matched to the wrong one, it would be a clearance
// recorded as heard that never was.
func TestAnAnswerToNoKnownTransmissionTellsNobody(t *testing.T) {
	f, streams := tapped(t, nil)
	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	sent := heardBy(t, f.streams, airtimeFlight)
	require.Len(t, sent, 1)
	answer := func(generation uint64) event.Envelope {
		envelope, err := event.New("answer", event.TypeDeliveryResult, f.now,
			gateway.DeliveryResult{FlightID: airtimeFlight, Generation: generation, OK: true, At: f.now})
		require.NoError(t, err)
		return envelope
	}
	known := sent[0].Generation
	newer, stray, unreadable := answer(known), answer(known), answer(known)
	newer.SchemaVersion++
	stray.Type = event.TypeWeatherReported
	unreadable.Payload = json.RawMessage(`["not", "an", "object"]`)
	streams.acked = nil

	require.NoError(t, f.worker.Acknowledge(t.Context(), []event.Delivery{
		{EntryID: "1-0", Event: answer(0)}, {EntryID: "2-0", Event: answer(known + 100)},
		{EntryID: "3-0", Event: newer}, {EntryID: "4-0", Event: stray}, {EntryID: "5-0", Event: unreadable},
	}))

	assert.Empty(t, told(t, f.streams, airtimeFlight))
	assert.Equal(t, []string{"1-0", "2-0", "3-0", "4-0", "5-0"}, streams.acked)
}

// A controller that could not be told how its transmission went is told when it
// can be: the answer stays unacknowledged until then.
func TestAnAnswerTheControllerCouldNotBeGivenIsKept(t *testing.T) {
	f, streams := tapped(t, nil)
	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	sent := heardBy(t, f.streams, airtimeFlight)
	require.Len(t, sent, 1)
	envelope, err := event.New("answer", event.TypeDeliveryResult, f.now,
		gateway.DeliveryResult{FlightID: airtimeFlight, Generation: sent[0].Generation, OK: true, At: f.now})
	require.NoError(t, err)
	answer := []event.Delivery{{EntryID: "9-0", Event: envelope}}
	streams.acked, streams.refused = nil, atcruntime.InputStreamFor(contract.RoleGround, airtimeFlight)

	require.ErrorIs(t, f.worker.Acknowledge(t.Context(), answer), errDown)
	assert.Empty(t, streams.acked)

	streams.refused = ""
	require.NoError(t, f.worker.Acknowledge(t.Context(), answer))
	assert.Len(t, told(t, f.streams, airtimeFlight), 1)
	assert.Equal(t, []string{"9-0"}, streams.acked)
}

// Words for a pilot who has gone are reported to the controller as unheard,
// once, and not said to whoever is left on the channel.
func TestWordsForAPilotWhoHasGoneAreReportedUnheard(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	gone := tunedIn(now, airtimeFlight, airtimeChannel)
	gone.Connected = false
	f, _ := tapped(t, &aFrequency{records: []flight.Record{gone, tunedIn(now, "flight-b", airtimeChannel)}})
	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)

	assert.Empty(t, f.spoken())
	assert.Empty(t, heardBy(t, f.streams, "flight-b"))
	assert.Empty(t, f.aired())
	inputs := told(t, f.streams, airtimeFlight)
	require.Len(t, inputs, 1)
	require.NotNil(t, inputs[0].Delivery)
	assert.False(t, inputs[0].Delivery.Delivered)
	assert.Equal(t, "taxi-1", inputs[0].Delivery.TransmissionID)
	assert.Equal(t, "aircraft_not_listening_on_frequency", inputs[0].Delivery.Reason)
}
