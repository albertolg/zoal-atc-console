package flightreplay

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

func captured(t *testing.T) *Flight {
	t.Helper()
	at := time.Date(2026, 10, 5, 14, 5, 25, 0, time.UTC)
	telemetry := event.Envelope{
		ID: "c1-1-1:telemetry-1", Type: "plugin.telemetry", OccurredAt: at, FlightID: "7a90",
		Payload: json.RawMessage(`{"flight_id":"7a90","installation_id":"7a90","connection_id":"c1-1-1",` +
			`"observed_at":"2026-10-05T14:05:25Z","state":{"callsign":"","mode_s":7128442,"latitude_deg":45.3}}`),
	}
	transcript := event.Envelope{
		ID: "c1-1-1-1:stt-completed", Type: "stt.completed", OccurredAt: at.Add(time.Minute), FlightID: "7a90",
		CorrelationID: "c1-1-1-1",
		Payload: json.RawMessage(`{"turn_id":"c1-1-1-1","flight_id":"7a90","session_id":"7a90",` +
			`"transcript":{"text":"Good morning AC21 ready to copy, AC 21"}}`),
	}
	return &Flight{
		Telemetry: []event.Envelope{telemetry}, Transcripts: []event.Envelope{transcript},
		Plan: &contract.FlightPlan{Callsign: "AC21", Destination: "CYVR"},
	}
}

// A copy is another aircraft: its own flight, callsign, transponder and
// identifiers, later by the offset, flying the same path.
func TestACopyIsAnotherAircraftLater(t *testing.T) {
	original := captured(t)
	copied, err := original.Copy(CopyAs{
		Callsign: "AC22", FlightID: "ac22", ModeS: 7128443, Offset: 2 * time.Minute,
	})
	require.NoError(t, err)

	tick := copied.Telemetry[0]
	assert.Equal(t, "ac22", tick.FlightID)
	assert.Equal(t, "c1-1-1:telemetry-1~ac22", tick.ID)
	assert.Equal(t, original.Telemetry[0].OccurredAt.Add(2*time.Minute), tick.OccurredAt)
	var telemetry map[string]any
	require.NoError(t, json.Unmarshal(tick.Payload, &telemetry))
	assert.Equal(t, "ac22", telemetry["installation_id"])
	assert.Equal(t, "c1-1-1~ac22", telemetry["connection_id"])
	assert.Equal(t, "2026-10-05T14:07:25Z", telemetry["observed_at"])
	state := telemetry["state"].(map[string]any)
	assert.Equal(t, "AC22", state["callsign"])
	assert.Equal(t, float64(7128443), state["mode_s"])
	assert.Equal(t, 45.3, state["latitude_deg"], "the same path")

	said := copied.Transcripts[0]
	assert.Equal(t, "c1-1-1-1~ac22", said.CorrelationID)
	var transcript map[string]any
	require.NoError(t, json.Unmarshal(said.Payload, &transcript))
	assert.Equal(t, "c1-1-1-1~ac22", transcript["turn_id"])
	assert.Equal(t, "Good morning AC22 ready to copy, AC22",
		transcript["transcript"].(map[string]any)["text"])

	assert.Equal(t, "AC22", copied.Plan.Callsign)
	assert.Equal(t, "AC21", original.Plan.Callsign, "the original is untouched")
	assert.Equal(t, "7a90", original.Telemetry[0].FlightID)
}

// Until keeps the part of the flight worth flying again.
func TestUntilCutsTheFlight(t *testing.T) {
	original := captured(t)
	cut := original.Until(original.Telemetry[0].OccurredAt.Add(30 * time.Second))
	assert.Len(t, cut.Telemetry, 1)
	assert.Empty(t, cut.Transcripts)
}

// A faster copy flies the same path in less time once airborne, and says so in
// the speeds it reports. On the ground it is the original.
func TestAFasterCopyGainsAfterTakeoff(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	var ticks []event.Envelope
	for i, airborne := range []bool{false, false, true, true} {
		at := start.Add(time.Duration(i) * time.Minute)
		body, err := json.Marshal(map[string]any{"state": map[string]any{
			"latitude_deg": 45.3, "longitude_deg": -75.6 + float64(i)*0.1,
			"on_ground": !airborne, "groundspeed_kts": 200.0,
		}})
		require.NoError(t, err)
		ticks = append(ticks, event.Envelope{ID: fmt.Sprint(i), OccurredAt: at, FlightID: "a", Payload: body})
	}
	original := &Flight{Telemetry: ticks, Plan: &contract.FlightPlan{Callsign: "AC21"}}

	faster, err := original.Copy(CopyAs{Callsign: "AC22", FlightID: "b", ModeS: 2,
		Offset: 2 * time.Minute, Speed: 1.25})
	require.NoError(t, err)

	assert.Equal(t, start.Add(1*time.Minute+2*time.Minute), faster.Telemetry[1].OccurredAt, "taxiing is not faster")
	assert.Equal(t, start.Add(2*time.Minute+2*time.Minute), faster.Telemetry[2].OccurredAt, "takeoff is where it starts")
	// One minute of the original's flying is forty-eight seconds of the copy's.
	assert.Equal(t, start.Add(2*time.Minute+48*time.Second+2*time.Minute), faster.Telemetry[3].OccurredAt)
	var state struct {
		State map[string]any `json:"state"`
	}
	require.NoError(t, json.Unmarshal(faster.Telemetry[3].Payload, &state))
	assert.Equal(t, 250.0, state.State["groundspeed_kts"])
}

// A copy that taxis faster reaches the runway sooner, and its flight is the
// same flight from there.
func TestAFasterTaxiReachesTheRunwaySooner(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	var ticks []event.Envelope
	// Parked a minute, taxiing four, airborne after.
	for i, step := range []struct {
		airborne bool
		speed    float64
	}{{false, 0}, {false, 15}, {false, 15}, {false, 15}, {false, 15}, {false, 15}, {true, 200}} {
		at := start.Add(time.Duration(i) * time.Minute)
		body, err := json.Marshal(map[string]any{"state": map[string]any{
			"latitude_deg": 45.3, "longitude_deg": -75.6 + float64(i)*0.01,
			"on_ground": !step.airborne, "groundspeed_kts": step.speed,
		}})
		require.NoError(t, err)
		ticks = append(ticks, event.Envelope{ID: fmt.Sprint(i), OccurredAt: at, FlightID: "a", Payload: body})
	}
	original := &Flight{Telemetry: ticks, Plan: &contract.FlightPlan{Callsign: "AC21"}}

	quick, err := original.Copy(CopyAs{Callsign: "AC24", FlightID: "d", ModeS: 4, TaxiSpeed: 1.25})
	require.NoError(t, err)

	assert.Equal(t, start.Add(time.Minute), quick.Telemetry[1].OccurredAt, "parked is parked")
	// Five minutes from first moving to takeoff, at a quarter faster, is four.
	assert.Equal(t, start.Add(5*time.Minute), quick.Telemetry[6].OccurredAt)
	var state struct {
		State map[string]any `json:"state"`
	}
	require.NoError(t, json.Unmarshal(quick.Telemetry[3].Payload, &state))
	assert.Equal(t, 18.75, state.State["groundspeed_kts"])
}

// Pushing back and starting engines is not taxiing, and a copy that taxis
// slower does not stand on the apron longer for it: the taxi speed starts where
// the gate area ends.
func TestTaxiSpeedLeavesThePushbackAlone(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	var ticks []event.Envelope
	// Pushed back fifty metres, stood two minutes, then taxied out.
	for i, step := range []struct {
		east  float64
		speed float64
	}{{0, 0}, {50, 4}, {50, 0}, {50, 0}, {500, 15}, {1000, 15}} {
		at := start.Add(time.Duration(i) * time.Minute)
		body, err := json.Marshal(map[string]any{"state": map[string]any{
			"latitude_deg": 45.3, "longitude_deg": -75.6 + step.east/(111320*0.7034),
			"on_ground": true, "groundspeed_kts": step.speed,
		}})
		require.NoError(t, err)
		ticks = append(ticks, event.Envelope{ID: fmt.Sprint(i), OccurredAt: at, FlightID: "a", Payload: body})
	}
	original := &Flight{Telemetry: ticks, Plan: &contract.FlightPlan{Callsign: "AC21"}}

	slow, err := original.Copy(CopyAs{Callsign: "AC23", FlightID: "c", ModeS: 3, TaxiSpeed: 0.75})
	require.NoError(t, err)
	assert.Equal(t, start.Add(4*time.Minute), slow.Telemetry[4].OccurredAt, "out of the apron when the original was")
	assert.Equal(t, start.Add(4*time.Minute+80*time.Second), slow.Telemetry[5].OccurredAt, "and slower from there")
}
