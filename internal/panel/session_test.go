package panel_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// A console identifies a flight by the plugin installation, so nothing else
// distinguishes flying again tomorrow from still sitting at the gate. This is
// the pilot saying which it is.
func TestEndingTheSessionPublishesOneFactAboutTheFlight(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 4, Action: panel.ActionEndFlightSession,
	})
	require.True(t, answer.OK, answer.Error)

	entries, err := f.streams.Tail(t.Context(), flight.SessionEndedStream, 5)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, event.TypeFlightSessionEnded, entries[0].Event.Type)

	var ended flight.SessionEnded
	require.NoError(t, json.Unmarshal(entries[0].Event.Payload, &ended))
	assert.Equal(t, "flight-1", ended.FlightID)
	assert.Equal(t, "pilot_ended", ended.Reason)
	assert.False(t, ended.At.IsZero())
}

// The panel retries a promise it never saw settle. Ending one session twice is
// not ending two: the id is the fact's own, so whoever carries it deduplicates.
func TestARetriedEndIsTheSameEndedSession(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	request := gateway.PanelRequest{RequestID: 4, Action: panel.ActionEndFlightSession}
	require.True(t, f.ask(t, request).OK)
	require.True(t, f.ask(t, request).OK)

	entries, err := f.streams.Tail(t.Context(), flight.SessionEndedStream, 5)
	require.NoError(t, err)
	require.Len(t, entries, 2, "the stream holds both; the id is what makes them one fact")
	assert.Equal(t, entries[0].Event.ID, entries[1].Event.ID)
}

// Nothing here decides what an ended session costs anybody. The answer says the
// console took the message, because that is all this has done: a role retiring
// its state is a turn that has not happened yet.
func TestEndingTheSessionPromisesNothingAboutAClearance(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 4, Action: panel.ActionEndFlightSession,
	})
	require.True(t, answer.OK, answer.Error)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(answer.Payload, &payload))
	assert.Equal(t, map[string]any{"accepted": true}, payload)
}

// The panel numbers its requests from one again on every connection. Pressing
// "new flight" on 22 October at 16:32, 18:00 and 21:09 was request 3 each time,
// and every controller dropped the second and third as duplicates of the
// first: the next departure out of CYUL was answered from the last one. The
// same request on a later connection is another press.
func TestTheSamePressOnALaterConnectionIsAnotherEndedSession(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})

	require.True(t, f.ask(t, gateway.PanelRequest{
		Epoch: 13, RequestID: 3, Action: panel.ActionEndFlightSession,
	}).OK)
	require.True(t, f.ask(t, gateway.PanelRequest{
		Epoch: 15, RequestID: 3, Action: panel.ActionEndFlightSession,
	}).OK)

	entries, err := f.streams.Tail(t.Context(), flight.SessionEndedStream, 5)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.NotEqual(t, entries[0].Event.ID, entries[1].Event.ID)
}
