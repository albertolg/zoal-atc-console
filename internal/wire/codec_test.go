package wire

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The frames byte for byte, because a cockpit already flying reads these keys
// in this order and cannot be told that one has moved.
func TestEveryFrameIsWrittenExactlyAsTheAircraftReadsIt(t *testing.T) {
	for name, test := range map[string]struct {
		frame Frame
		want  string
	}{
		"a clearance": {
			&ATCReply{Type: TypeATCReply, SessionID: "s1", Category: "instruction", Speak: true, Generation: 42,
				Voice: 4, FrequencyHz: 121_900_000, Language: "fr", Text: "roulez <A> & B"},
			`{"type":"atc_reply","session_id":"s1","category":"instruction","speak":true,"generation":42,` +
				`"voice":4,"frequency_hz":121900000,"language":"fr","text":"roulez <A> & B"}`,
		},
		"another aircraft's call": {
			&ATCReply{Type: TypeATCReply, Speak: true, Speaker: SpeakerPilot, HeardID: "call-3", Text: "request taxi"},
			`{"type":"atc_reply","speak":true,"generation":0,"speaker":"pilot","heard_id":"call-3","text":"request taxi"}`,
		},
		"a reply that is only shown": {
			&ATCReply{Type: TypeATCReply, Text: "roger"},
			`{"type":"atc_reply","speak":false,"generation":0,"text":"roger"}`,
		},
		"a report interval": {
			&TelemetryControl{Type: TypeTelemetryControl, Profile: "surface", IntervalSecs: 0.2},
			`{"type":"telemetry_control","profile":"surface","interval_secs":0.2}`,
		},
		"an interval handed back to the aircraft": {
			&TelemetryControl{Type: TypeTelemetryControl},
			`{"type":"telemetry_control","interval_secs":0}`,
		},
		"a dataref query": {
			&TelemetryQuery{Type: TypeTelemetryQuery, QueryID: 9, Datarefs: []string{"sim/a", "sim/b"}},
			`{"type":"telemetry_query","query_id":9,"datarefs":["sim/a","sim/b"]}`,
		},
		"a tune": {
			&RadioTune{Type: TypeRadioTune, FrequencyMHz: 118.805, COM: 2, Target: "active"},
			`{"type":"radio_tune","frequency_mhz":118.805,"com":2,"target":"active"}`,
		},
		"a transcription prompt": {
			&STTContext{Type: TypeSTTContext, Language: "en", Prompt: "ACA21, Ottawa Ground"},
			`{"type":"stt_context","language":"en","prompt":"ACA21, Ottawa Ground"}`,
		},
		"a panel answer": {
			NewGUIResponse(41, json.RawMessage(`{"ok":false,"text":"A & B"}`)),
			`{"type":"gui_response","request_id":41,"ok":true,"payload":{"ok":false,"text":"A & B"}}`,
		},
		"a panel answer with nothing to show": {
			NewGUIResponse(3, nil),
			`{"type":"gui_response","request_id":3,"ok":true,"payload":null}`,
		},
		"a panel refusal": {
			NewGUIRefusal(7, "no flight plan"),
			`{"type":"gui_response","request_id":7,"ok":false,"payload":null,"error":"no flight plan"}`,
		},
		"a pushed update": {
			NewGUIEvent("comm_log", json.RawMessage(`[{"event":"x"}]`)),
			`{"type":"gui_event","event":"comm_log","payload":[{"event":"x"}]}`,
		},
		"a pushed update that clears": {
			NewGUIEvent("menu", nil),
			`{"type":"gui_event","event":"menu","payload":null}`,
		},
		"a taxi route": {
			NewTaxiRoute(TaxiRoute{Rev: 5, Station: "CYOW_GND", RouteID: "r1", Airport: "CYOW", DestinationRunway: true,
				Points:   []TaxiRoutePoint{{LatDeg: 45.32, LonDeg: -75.67}, {LatDeg: 45.33, LonDeg: -75.66, HoldShort: "25"}},
				Taxiways: []string{"A", "B"}, Destination: "runway 25", Scenery: "CYOW Ottawa"}),
			`{"type":"taxi_route","rev":5,"station":"CYOW_GND","route_id":"r1","airport":"CYOW","destination_runway":true,` +
				`"points":[{"lat_deg":45.32,"lon_deg":-75.67},{"lat_deg":45.33,"lon_deg":-75.66,"hold_short":"25"}],` +
				`"taxiways":["A","B"],"destination":"runway 25","scenery":"CYOW Ottawa"}`,
		},
		"a taxi route taken down": {
			NewTaxiRoute(TaxiRoute{Rev: 6, Station: "CYOW_GND"}),
			`{"type":"taxi_route","rev":6,"station":"CYOW_GND","route_id":"","airport":"","destination_runway":false,` +
				`"points":[],"taxiways":[],"destination":"","scenery":""}`,
		},
		"traffic with nobody there": {
			NewTraffic(8, 1764100000123, nil, []string{"ai:ACA451"}),
			`{"type":"traffic","seq":8,"server_time_ms":1764100000123,"targets":[],"removed":["ai:ACA451"]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := Encode(test.frame)
			require.NoError(t, err)
			assert.Equal(t, test.want, string(out))
		})
	}
}

// What the console wrote reads back as what it meant, for the aircraft the
// console flies and for the gateway, which reads a reply it could not deliver.
func TestAFrameTheConsoleSentReadsBackAsItself(t *testing.T) {
	for _, sent := range []Frame{
		&ATCReply{Type: TypeATCReply, SessionID: "s1", Speak: true, Generation: 42, Voice: 4,
			FrequencyHz: 121_900_000, Text: `Montréal, "generation": 7`},
		&TelemetryControl{Type: TypeTelemetryControl, Profile: "surface", IntervalSecs: 0.2},
		&TelemetryQuery{Type: TypeTelemetryQuery, QueryID: 9, Datarefs: []string{"sim/a"}},
		&RadioTune{Type: TypeRadioTune, FrequencyMHz: 118.805, COM: 2, Target: "active"},
		NewGUIResponse(41, json.RawMessage(`{"a":[1,2]}`)),
		NewGUIRefusal(7, "no flight plan"),
		NewGUIEvent("comm_log", json.RawMessage(`[1]`)),
		&STTContext{Type: TypeSTTContext, Language: "en", Prompt: "ACA21"},
		NewTaxiRoute(TaxiRoute{Rev: 5, Station: "CYOW_GND", Points: []TaxiRoutePoint{{LatDeg: 45.3, HoldShort: "25"}}}),
		&Traffic{Type: TypeTraffic, Seq: 3, ServerTimeMs: 1, Targets: []TrafficAircraft{{ID: "ai:1", LatDeg: 45.3}}, Removed: []string{"ai:2"}},
	} {
		t.Run(sent.FrameType(), func(t *testing.T) {
			out, err := Encode(sent)
			require.NoError(t, err)
			read, err := DecodeToAircraft(out)
			require.NoError(t, err)
			assert.Equal(t, sent, read)
		})
	}
}

// Each frame an aircraft sends, as the shipped client writes it.
func TestEveryFrameAnAircraftSendsIsReadForWhatItIs(t *testing.T) {
	for raw, want := range map[string]Frame{
		`{"type":"hello","protocol":3,"client_id":"a","simbrief_id":"77","capabilities":["heard_ack_v1"],"language":"fr"}`: &Hello{Type: "hello", Protocol: 3, ClientID: "a", SimbriefID: "77", Capabilities: []string{CapabilityHeardAck}, Language: "fr"},
		`{"type":"telemetry","session_id":"s"}`: &Telemetry{Type: "telemetry", SessionID: "s"},
		`{"type":"telemetry_query_result","query_id":9,"values":{"sim/a":1.5}}`: &TelemetryQueryResult{
			Type: "telemetry_query_result", QueryID: 9, Values: map[string]float64{"sim/a": 1.5}},
		`{"type":"speak_ack","session_id":"s","generation":42,"ok":true,"speech_api":"kokoro","speech_api_called":true,` +
			`"ack_basis":"played","plugin_queue_ms":10,"estimated_duration_ms":2000,"speech_elapsed_ms":2100}`: &SpeakAck{
			Type: "speak_ack", SessionID: "s", Generation: 42, OK: true, SpeechAPI: "kokoro", SpeechAPICalled: true,
			AckBasis: "played", PluginQueueMS: 10, EstimatedDurationMS: 2000, SpeechElapsedMS: 2100},
		`{"type":"speak_ack","generation":0,"ok":false,"heard_id":"call-3"}`: &SpeakAck{Type: "speak_ack", HeardID: "call-3"},
		`{"type":"audio_start","session_id":"s","sequence":2,"sample_rate_hz":16000,"channels":1,"format":"pcm_s16le"}`: &AudioStart{
			Type: "audio_start", SessionID: "s", Sequence: 2, SampleRateHz: 16000, Channels: 1, Format: "pcm_s16le"},
		`{"type":"audio_chunk","session_id":"s","sequence":2,"pcm16_base64":"+/8AAQ=="}`: &AudioChunk{
			Type: "audio_chunk", SessionID: "s", Sequence: 2, PCM16Base64: "+/8AAQ=="},
		`{"type":"audio_end","session_id":"s","sequence":2,"duration_ms":1400}`: &AudioEnd{
			Type: "audio_end", SessionID: "s", Sequence: 2, DurationMS: 1400},
		`{"type":"audio_cancel","session_id":"s","sequence":2}`: &AudioCancel{Type: "audio_cancel", SessionID: "s", Sequence: 2},
		`{"type":"weather_metar","text":"CYOW 241200Z 25010KT\nCYUL 241200Z 24008KT"}`: &WeatherMETAR{
			Type: "weather_metar", Text: "CYOW 241200Z 25010KT\nCYUL 241200Z 24008KT"},
		`{"type":"gui_request","request_id":41,"action":"chat.send","payload":{"text": "taxi"}}`: &GUIRequest{
			Type: "gui_request", RequestID: 41, Action: "chat.send", Payload: json.RawMessage(`{"text": "taxi"}`)},
		`{"type":"gui_subscribe","request_id":1,"topics":["comm_log","menu"]}`: &GUISubscribe{
			Type: "gui_subscribe", RequestID: 1, Topics: []string{"comm_log", "menu"}},
		`{"type":"transcript","session_id":"s","sequence":2,"duration_ms":900,"confidence":0.1,"no_speech":true,"model":"m","text":""}`: &Transcript{
			Type: "transcript", SessionID: "s", Sequence: 2, DurationMS: 900, Confidence: 0.1, NoSpeech: true, Model: "m"},
	} {
		t.Run(want.FrameType(), func(t *testing.T) {
			read, err := DecodeFromAircraft([]byte(raw))
			require.NoError(t, err)
			assert.Equal(t, want, read)
			assert.Contains(t, raw, `{"type":"`+read.FrameType()+`"`)
		})
	}
}

// A frame that cannot be read is refused whole: half a position or half a turn
// is never handed on as if it had arrived.
func TestAMalformedFrameIsRefusedWhole(t *testing.T) {
	for name, raw := range map[string]string{
		"nothing":                        ``,
		"not JSON":                       `hello`,
		"cut off":                        `{"type":"audio_end","session_id":"s","sequ`,
		"two frames in one":              `{"type":"audio_cancel"}{"type":"audio_cancel"}`,
		"a list":                         `[{"type":"hello"}]`,
		"null":                           `null`,
		"a type that is a number":        `{"type":7}`,
		"an empty type":                  `{"type":""}`,
		"a sequence below zero":          `{"type":"audio_end","sequence":-1}`,
		"a sequence in quotes":           `{"type":"audio_end","sequence":"2"}`,
		"a latitude in words":            `{"type":"telemetry","telemetry":{"latitude_deg":"north"}}`,
		"telemetry that is a list":       `{"type":"telemetry","telemetry":[]}`,
		"a dataref that is not a number": `{"type":"telemetry_query_result","query_id":1,"values":{"sim/a":"x"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			frame, err := DecodeFromAircraft([]byte(raw))
			require.Error(t, err)
			assert.Nil(t, frame)
		})
	}
}

// The two directions are two vocabularies: an aircraft that sends the console
// one of its own frames has not issued a clearance.
func TestAFrameGoingTheWrongWayIsUnknown(t *testing.T) {
	reply := []byte(`{"type":"atc_reply","generation":1,"text":"cleared to land"}`)
	frame, err := DecodeFromAircraft(reply)
	require.NoError(t, err)
	assert.Equal(t, &Unknown{Type: TypeATCReply, Raw: reply}, frame)

	telemetry := []byte(`{"type":"telemetry","session_id":"s"}`)
	frame, err = DecodeToAircraft(telemetry)
	require.NoError(t, err)
	assert.Equal(t, &Unknown{Type: TypeTelemetry, Raw: telemetry}, frame)
}

// A socket reads its next frame into the same buffer, so what an unknown frame
// carried has to be its own copy.
func TestAnUnknownFrameKeepsItsBytesWhenTheBufferIsReused(t *testing.T) {
	buffer := []byte(`{"type":"newer","x":1}`)
	frame, err := DecodeFromAircraft(buffer)
	require.NoError(t, err)
	copy(buffer, `{"type":"other","x":2}`)

	unknown, ok := frame.(*Unknown)
	require.True(t, ok)
	assert.Equal(t, "newer", unknown.FrameType())
	assert.Equal(t, `{"type":"newer","x":1}`, string(unknown.Raw))
}

// JSON has no way to write these, and a panel payload that is not JSON would
// break the frame around it. Nothing is sent rather than something unreadable.
func TestAFrameThatCannotBeWrittenIsAnErrorAndNoBytes(t *testing.T) {
	for name, frame := range map[string]Frame{
		"a frequency that is no number": &RadioTune{Type: TypeRadioTune, FrequencyMHz: math.NaN()},
		"an endless interval":           &TelemetryControl{Type: TypeTelemetryControl, IntervalSecs: math.Inf(1)},
		"a payload cut off":             NewGUIResponse(1, json.RawMessage(`{"text":`)),
	} {
		t.Run(name, func(t *testing.T) {
			out, err := Encode(frame)
			require.Error(t, err)
			assert.Nil(t, out)
		})
	}
}
