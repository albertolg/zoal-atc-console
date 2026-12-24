package wire

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The client reads the envelope with a flat key search and each target on its
// own, so the envelope's scalar keys must come before the targets array, and a
// target's free text after its numbers.
func TestTheTrafficEnvelopeLeadsWithItsOwnKeys(t *testing.T) {
	frame := NewTraffic(7, 1764100000123, []TrafficAircraft{{
		ID: "ai:ACA451", Kind: TrafficKindAI, TMs: 1764100000100, LatDeg: 45.3, LonDeg: -75.6,
		AltFtMSL: 3000, ICAOType: "A320", Airline: "ACA", Callsign: `ACA451 "seq": 9`,
	}}, nil)
	out, err := Encode(frame)
	require.NoError(t, err)
	text := string(out)
	assert.True(t, strings.HasPrefix(text, `{"type":"traffic","seq":7,"server_time_ms":1764100000123,"targets":[`), text)
	assert.True(t, strings.HasSuffix(text, `"removed":[]}`), "removed is [] rather than null: %s", text)
	target := text[strings.Index(text, `[{`)+1 : strings.LastIndex(text, `}]`)+1]
	assert.Less(t, strings.Index(target, `"t_ms"`), strings.Index(target, `"callsign"`))
	assert.Less(t, strings.Index(target, `"lights"`), strings.Index(target, `"icao_type"`), "free text goes last")
}

func TestRenderFieldsArriveFlatInTheTelemetryBody(t *testing.T) {
	var frame Telemetry
	require.NoError(t, json.Unmarshal([]byte(`{"type":"telemetry","telemetry":{"latitude_deg":45.3,
		"pitch_deg":4.5,"gear":1,"lights":19,"livery":"Air Canada"}}`), &frame))
	require.NotNil(t, frame.State.PitchDeg)
	assert.Equal(t, 4.5, *frame.State.PitchDeg)
	assert.Equal(t, uint32(19), *frame.State.Lights)
	assert.Equal(t, "Air Canada", frame.State.Livery)
	assert.Nil(t, frame.State.RollDeg, "a field the client did not send stays absent")
}
