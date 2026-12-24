package wire

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Gotcha 1. The aircraft's JSON parser turns every \uXXXX escape into a literal
// '?'. encoding/json escapes <, > and & that way by default, so an ATC reply
// containing an ampersand would reach the pilot as "?" unless Encode disables it.
func TestEncodeDoesNotUnicodeEscape(t *testing.T) {
	reply := &ATCReply{
		Type:       TypeATCReply,
		Generation: 1,
		Text:       "contact ground point 8 on 121.9 <after> landing & vacating",
	}
	out, err := Encode(reply)
	require.NoError(t, err)

	assert.NotContains(t, string(out), `\u`,
		"a \\uXXXX escape reaches the pilot as a literal '?'")
	assert.Contains(t, string(out), "<after> landing & vacating")

	// The same value through the standard marshaller, to show the bug is real
	// and that Encode is what avoids it.
	std, err := json.Marshal(reply)
	require.NoError(t, err)
	assert.Contains(t, string(std), `\u0026`,
		"json.Marshal still escapes; this is why Encode exists")
}

// Gotcha 2. The aircraft finds a field by searching for a bare `"key"` followed
// by a colon, from the start of the document, taking the first hit and ignoring
// nesting. Every frame must therefore be flat and lead with "type", so that
// nothing inside it can answer for the envelope.
func TestTypeIsFirstKey(t *testing.T) {
	frames := []Frame{
		&ATCReply{Type: TypeATCReply, Text: "roger"},
		&TelemetryControl{Type: TypeTelemetryControl, IntervalSecs: 1},
		&TelemetryQuery{Type: TypeTelemetryQuery, QueryID: 1},
		&RadioTune{Type: TypeRadioTune, FrequencyMHz: 121.9},
	}
	for _, f := range frames {
		out, err := Encode(f)
		require.NoError(t, err, f.FrameType())
		assert.True(t, strings.HasPrefix(string(out), `{"type":`),
			"%s must lead with type, got %s", f.FrameType(), out)
	}
}

// Prose that mimics a key still goes last. It cannot actually shadow one — the
// quotes around it are escaped, and the search wants bare ones, which
// TestOnlyANestedKeyCanAnswerForTheEnvelopes checks against the parser itself —
// but one ordering rule is easier to keep than two.
func TestFreeTextCannotShadowRealKeys(t *testing.T) {
	reply := &ATCReply{
		Type:       TypeATCReply,
		Speak:      true,
		Generation: 42,
		Text:       `say again, "generation": 7 and "speak": false`,
	}
	out, err := Encode(reply)
	require.NoError(t, err)

	body := string(out)
	assert.Less(t, strings.Index(body, `"generation":`), strings.Index(body, `"text":`),
		"the real generation key must appear before any prose that mimics it")
	assert.Less(t, strings.Index(body, `"speak":`), strings.Index(body, `"text":`),
		"the real speak key must appear before any prose that mimics it")
}

func TestDecodeTelemetry(t *testing.T) {
	raw := `{"type":"telemetry","session_id":"a1b2","telemetry":{` +
		`"latitude_deg":37.461,"longitude_deg":-122.115,"altitude_ft_msl":6.5,` +
		`"height_agl_ft":0.1,"groundspeed_kts":0,"indicated_airspeed_kts":0,` +
		`"vertical_speed_fpm":0,"heading_true_deg":313.2,"on_ground":true,` +
		`"callsign":"JIA5419","icao_type":"SR22","mode_s":31,` +
		`"com1_freq_mhz":118.6,"com2_freq_mhz":121.9,"com1_standby_mhz":121.6,` +
		`"com2_standby_mhz":118.6,"active_com":1,"airport_id":"KPAO",` +
		`"airport_name":"Palo Alto","wind_direction_deg":300,"wind_speed_kt":8,` +
		`"visibility_m":16093,"cloud_type":0,"cloud_base_ft_msl":0,` +
		`"temperature_c":18,"dewpoint_c":9,"qnh_inhg":29.92,"qnh_hpa":1013.2,` +
		`"transponder_code":1200,"transponder_mode":1,"traffic_status":"current",` +
		`"traffic_truncated":false,"traffic_reported":2,"traffic_seen":1,` +
		`"traffic_dropped_range":0,"traffic_dropped_vertical":0,"traffic_dropped_cap":0,` +
		`"traffic":[{"id":11259375,"callsign":"SWA123","icao_type":"B738",` +
		`"lat_deg":37.5,"lon_deg":-122.2,"alt_ft_msl":3000,"groundspeed_kts":210,` +
		`"vertical_speed_fpm":-700,"track_deg":130,"heading_deg":128,"on_ground":false}],` +
		`"paused":false,"now_secs":1234.5}}`

	f, err := DecodeFromAircraft([]byte(raw))
	require.NoError(t, err)
	tel, ok := f.(*Telemetry)
	require.True(t, ok)
	assert.Equal(t, "a1b2", tel.SessionID)
	require.NotNil(t, tel.State)
	assert.Equal(t, "KPAO", tel.State.AirportID)
	assert.Equal(t, "JIA5419", tel.State.Callsign)
	assert.Equal(t, "SR22", tel.State.ICAOType)
	assert.Equal(t, 0x1F, tel.State.ModeS)
	assert.Equal(t, TrafficCurrent, tel.State.TrafficStatus)
	assert.Equal(t, 1200, tel.State.TransponderCode)
	require.Len(t, tel.State.Traffic, 1)
	assert.Equal(t, "SWA123", tel.State.Traffic[0].Callsign)
	assert.False(t, tel.State.Traffic[0].OnGround)

	// The census is the point: one target reported that this frame does not
	// carry is a bound doing its job, not a broken feed.
	assert.Equal(t, 2, tel.State.TrafficReported)
	assert.Equal(t, 1, tel.State.TrafficSeen)
	assert.Nil(t, tel.State.SelectedAltitudeFt, "a plugin that predates the readings sends none")
}

// What the instruments are set to arrives after the shipped fields, from a
// plugin that sends them.
func TestDecodeTelemetryWithTheCockpit(t *testing.T) {
	raw := `{"type":"telemetry","session_id":"a1b2","telemetry":{` +
		`"latitude_deg":46.98,"longitude_deg":-82.29,"altitude_ft_msl":38748,` +
		`"transponder_code":4021,"transponder_mode":3,` +
		`"selected_altitude_ft":39000,"baro_setting_inhg":29.92,"selected_heading_deg":101,` +
		`"traffic_status":"current","traffic":[]}}`
	f, err := DecodeFromAircraft([]byte(raw))
	require.NoError(t, err)
	tel := f.(*Telemetry)
	require.NotNil(t, tel.State.SelectedAltitudeFt)
	assert.InDelta(t, 39000, *tel.State.SelectedAltitudeFt, 1e-9)
	assert.InDelta(t, 29.92, *tel.State.BaroSettingInHg, 1e-9)
	assert.InDelta(t, 101, *tel.State.SelectedHeadingDeg, 1e-9)
	assert.Equal(t, 3, tel.State.TransponderMode)
}

func TestDecodeHelloAndAudioTurn(t *testing.T) {
	f, err := DecodeFromAircraft([]byte(`{"type":"hello","protocol":2,"client_id":"0123456789abcdef"}`))
	require.NoError(t, err)
	h := f.(*Hello)
	assert.Equal(t, 2, h.Protocol)
	assert.Equal(t, "0123456789abcdef", h.ClientID)
	assert.Empty(t, h.SimbriefID, "simbrief_id is omitted, not empty-stringed, when unset")

	f, err = DecodeFromAircraft([]byte(`{"type":"audio_start","session_id":"s","sequence":1,"sample_rate_hz":16000,"channels":1,"format":"pcm_s16le"}`))
	require.NoError(t, err)
	start := f.(*AudioStart)
	assert.Equal(t, AudioSampleRateHz, start.SampleRateHz)
	assert.Equal(t, AudioFormat, start.Format)

	f, err = DecodeFromAircraft([]byte(`{"type":"audio_end","session_id":"s","sequence":1,"duration_ms":1400}`))
	require.NoError(t, err)
	assert.Equal(t, uint64(1400), f.(*AudioEnd).DurationMS)
}

func TestDecodeUnknownTypeIsCarriedNotRejected(t *testing.T) {
	f, err := DecodeFromAircraft([]byte(`{"type":"something_newer","x":1}`))
	require.NoError(t, err, "an aircraft newer than the console is not a protocol error")
	u, ok := f.(*Unknown)
	require.True(t, ok)
	assert.Equal(t, "something_newer", u.Type)
}

func TestDecodeRejectsFrameWithoutType(t *testing.T) {
	_, err := DecodeFromAircraft([]byte(`{"request_id":1}`))
	assert.Error(t, err)
}

func TestRadioTuneValidatesTheVHFBand(t *testing.T) {
	// The aircraft discards an out-of-band tune silently, so the console has to
	// be the one that notices.
	assert.NoError(t, (&RadioTune{FrequencyMHz: 118.8}).Validate())
	assert.Error(t, (&RadioTune{FrequencyMHz: math.NaN()}).Validate())
	assert.NoError(t, (&RadioTune{FrequencyMHz: VHFMaxMHz}).Validate())
	assert.Error(t, (&RadioTune{FrequencyMHz: 999.999}).Validate())
	assert.Error(t, (&RadioTune{FrequencyMHz: 117.9}).Validate())
}

// A client that transcribes in the cockpit says so in its hello, keys up with
// the radio it read, and sends the words.
func TestTheLocalTranscriptionFramesDecode(t *testing.T) {
	frame, err := DecodeFromAircraft([]byte(`{"type":"hello","protocol":3,"client_id":"a","capabilities":["local_stt"]}`))
	require.NoError(t, err)
	hello, ok := frame.(*Hello)
	require.True(t, ok)
	assert.Contains(t, hello.Capabilities, CapabilityLocalSTT)

	frame, err = DecodeFromAircraft([]byte(`{"type":"audio_start","session_id":"s","sequence":2,` +
		`"sample_rate_hz":16000,"channels":1,"format":"pcm_s16le","transmit_com":2,"frequency_hz":121900000}`))
	require.NoError(t, err)
	start, ok := frame.(*AudioStart)
	require.True(t, ok)
	assert.Equal(t, 2, start.TransmitCOM)
	assert.Equal(t, uint64(121_900_000), start.FrequencyHz)

	frame, err = DecodeFromAircraft([]byte(`{"type":"transcript","session_id":"s","sequence":2,"duration_ms":1500,` +
		`"confidence":0.8,"model":"m","words":[{"text":"roger","start_ms":0,"end_ms":300,"confidence":0.9}],"text":"roger"}`))
	require.NoError(t, err)
	transcript, ok := frame.(*Transcript)
	require.True(t, ok)
	assert.Equal(t, "roger", transcript.Text)
	require.Len(t, transcript.Words, 1)
}

// A station's voice goes before the words and is left out when the console
// has none to give, so a client that predates it reads exactly what it did.
func TestVoiceIsAdditiveAndPrecedesTheText(t *testing.T) {
	voiced, err := Encode(&ATCReply{Type: TypeATCReply, Generation: 3, Voice: 4, Text: "voice 9 is not a voice"})
	require.NoError(t, err)
	assert.Less(t, strings.Index(string(voiced), `"voice":4`), strings.Index(string(voiced), `"text"`))

	plain, err := Encode(&ATCReply{Type: TypeATCReply, Generation: 3, Text: "roger"})
	require.NoError(t, err)
	assert.NotContains(t, string(plain), `"voice"`)
	assert.NotContains(t, string(plain), `"frequency_hz"`)
}

// The channel a reply was said on goes before the words, so a transmission
// reading "contact 121.9" cannot answer for it.
func TestTheReplyNamesItsChannelBeforeTheText(t *testing.T) {
	out, err := Encode(&ATCReply{Type: TypeATCReply, Generation: 3, FrequencyHz: 121_900_000,
		Text: `say "frequency_hz":118700000`})
	require.NoError(t, err)
	assert.Less(t, strings.Index(string(out), `"frequency_hz":121900000`), strings.Index(string(out), `"text"`))
}
