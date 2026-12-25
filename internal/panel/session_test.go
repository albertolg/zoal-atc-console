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

// A console identifies a flight by the plugin installation, so only the pilot
// can say for certain that a new one has begun.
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

// The panel retries a promise it never saw settle. The retry has the same event
// ID, so it is deduplicated.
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

// The answer says only that the console took the message: the roles have not
// yet retired their state.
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

// The panel numbers its requests from one again on every connection, so the
// same request number on a later connection is another press, not a duplicate.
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
