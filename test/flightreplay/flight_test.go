package flightreplay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

func write(t *testing.T, dir, name string, envelopes ...event.Envelope) {
	t.Helper()
	var lines []byte
	for _, envelope := range envelopes {
		line, err := json.Marshal(envelope)
		require.NoError(t, err)
		lines = append(append(lines, line...), '\n')
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), lines, 0o644))
}

func recorded(id, flightID string, at time.Time) event.Envelope {
	return event.Envelope{ID: id, FlightID: flightID, OccurredAt: at,
		Payload: json.RawMessage(`{"state":{"latitude_deg":43.6,"longitude_deg":-79.7}}`)}
}

// Six aircraft the console flew were recorded in one directory on 26 November,
// and the replay took them for one: the arrival had a departure's plan, its
// callsign, and no reason to be vectored anywhere.
func TestFlightsRecordedTogetherAreReadApart(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 11, 26, 23, 53, 24, 0, time.UTC)
	write(t, dir, "telemetry.a.jsonl", recorded("t1", "arrival", at), recorded("t2", "departure", at.Add(time.Second)))
	write(t, dir, "presence.a.jsonl", recorded("p1", "arrival", at))
	write(t, dir, "transcripts.a.jsonl",
		recorded("s1", "departure", at.Add(9*time.Second)), recorded("s2", "arrival", at.Add(11*time.Second)))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "flight-plan.json"),
		[]byte(`{"flight_id":"departure","callsign":"ENY3610","destination":"KORD"}`), 0o644))

	flights, err := LoadAll(dir)
	require.NoError(t, err)
	require.Len(t, flights, 2)
	assert.Equal(t, "arrival", flights[0].FlightID())
	assert.Nil(t, flights[0].Plan, "the other's plan is not this one's")
	require.Len(t, flights[0].Transcripts, 1)
	assert.Equal(t, "s2", flights[0].Transcripts[0].ID)
	require.NotNil(t, flights[1].Plan)
	assert.Equal(t, "ENY3610", flights[1].Plan.Callsign)

	_, err = Load(dir)
	assert.ErrorContains(t, err, "holds 2 flights")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "flight-plan.arrival.json"),
		[]byte(`{"flight_id":"arrival","callsign":"ACA112","destination":"CYYZ","arrival_runway":"05"}`), 0o644))
	flights, err = LoadAll(dir)
	require.NoError(t, err)
	require.NotNil(t, flights[0].Plan)
	assert.Equal(t, "ACA112", flights[0].Plan.Callsign)
	assert.Equal(t, "05", flights[0].Plan.ArrivalRunway, "the runway it filed decides which of two in use it gets")
}

// A recording with no weather of its own is given the reports that were out,
// each when it was issued.
func TestWeatherIsWrittenInByHand(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 11, 26, 23, 53, 24, 0, time.UTC)
	write(t, dir, "telemetry.a.jsonl", recorded("t1", "a", at))
	write(t, dir, "transcripts.a.jsonl", recorded("s1", "a", at))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "weather.txt"), []byte(
		"2026/11/27 00:00\nYPPH 270000Z 18008KT CAVOK 17/09 Q1021\n\n"+
			"2026/11/26 23:30\nYPPH 262330Z 18006KT CAVOK 16/09 Q1021\n"), 0o644))

	flight, err := Load(dir)
	require.NoError(t, err)
	require.Len(t, flight.Weather, 2)
	assert.True(t, flight.Weather[0].OccurredAt.Equal(at), "already out, so known from the start")
	assert.True(t, flight.Weather[1].OccurredAt.Equal(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)))
	var report gateway.WeatherReport
	require.NoError(t, json.Unmarshal(flight.Weather[0].Payload, &report))
	assert.Contains(t, report.Text, "YPPH 262330Z")
}
