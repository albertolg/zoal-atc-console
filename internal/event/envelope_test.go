package event_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

func TestEnvelopeHasExplicitVersionedJSON(t *testing.T) {
	envelope, err := event.New("input-1", event.TypeControllerInput, time.Unix(123, 0), map[string]string{"role": "ground"})
	require.NoError(t, err)
	envelope.FlightID = "flight-1"

	body, err := json.Marshal(envelope)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"id":"input-1","type":"controller.input","schema_version":1,
		"occurred_at":"1970-01-01T00:02:03Z","flight_id":"flight-1",
		"payload":{"role":"ground"}
	}`, string(body))
}

func TestEnvelopeRejectsInvalidPayload(t *testing.T) {
	err := (&event.Envelope{
		ID: "broken", Type: event.TypeControllerInput, SchemaVersion: 1,
		OccurredAt: time.Now(), Payload: json.RawMessage(`{`),
	}).Validate()
	assert.ErrorContains(t, err, "valid JSON")
}
