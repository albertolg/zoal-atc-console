package flightreplay

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// A capture's first weather arrives ten minutes into the flight; the replay
// knows it from the start, but only what had been issued by then.
func TestTheReplayStartsWithTheWeatherAlreadyPublished(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 5, 6, 0, time.UTC)
	reported := start.Add(9 * time.Minute)
	body, err := json.Marshal(map[string]any{
		"identity":    map[string]any{"flight_id": "7a90"},
		"reported_at": reported,
		"text": "2026/10/05 13:00\nCYOW 051300Z 25012KT 15SM FEW040 BKN140 11/05 A2988\n\n" +
			"2026/10/05 14:10\nCYUL 051410Z 28010KT 30SM FEW015 12/08 A2982",
	})
	require.NoError(t, err)
	telemetry, err := json.Marshal(map[string]any{"state": map[string]any{"latitude_deg": 45.3, "longitude_deg": -75.6}})
	require.NoError(t, err)
	flight := &Flight{
		Telemetry: []event.Envelope{{ID: "t1", OccurredAt: start, FlightID: "7a90", Payload: telemetry}},
		Weather:   []event.Envelope{{ID: "w1", OccurredAt: reported, FlightID: "7a90", Payload: body}},
		Plan:      &contract.FlightPlan{Callsign: "AC21"},
	}

	played := timeline(flight)
	require.Len(t, played, 3, "the seed, the telemetry and the report as it came")
	seed := played[0]
	assert.Equal(t, gateway.WeatherStream, seed.stream)
	assert.True(t, seed.at.Equal(start))
	assert.Equal(t, "w1:seed", seed.envelope.ID)

	var report gateway.WeatherReport
	require.NoError(t, json.Unmarshal(seed.envelope.Payload, &report))
	assert.Contains(t, report.Text, "CYOW 051300Z")
	assert.NotContains(t, report.Text, "CYUL", "issued after the replay starts")
	assert.True(t, report.ReportedAt.Equal(start))

	assert.Equal(t, "w1", played[2].envelope.ID, "the real report still arrives when it did")
}

// A capture whose weather came first needs nothing.
func TestWeatherAlreadyAtTheStartIsNotSeeded(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 5, 6, 0, time.UTC)
	body, err := json.Marshal(map[string]any{"text": "2026/10/05 13:00\nCYOW 051300Z 25012KT 15SM A2988"})
	require.NoError(t, err)
	flight := &Flight{
		Weather: []event.Envelope{{ID: "w1", OccurredAt: start, FlightID: "7a90", Payload: body}},
		Plan:    &contract.FlightPlan{Callsign: "AC21"},
	}
	played := timeline(flight)
	require.Len(t, played, 1)
	assert.Equal(t, "w1", played[0].envelope.ID)
}
