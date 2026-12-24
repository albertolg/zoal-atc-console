//go:build plugin

// What this package encodes, read by the parser that will actually read it.
//
// Every other test in this package asserts this repository's understanding of
// the aircraft's hand-written JSON parser: that a \uXXXX escape becomes a
// literal '?', that a field is found by searching the document from the start.
// Those are the right assertions to have, and they are all secondhand. These
// compile the plugin's own source and ask it.
//
// They are behind a build tag for the same reason the transcriber is: they need
// a C++ toolchain and a source tree that is not this one. `make gate` is the
// untagged build and stays green without either; `make test-plugin` runs these.
package wire

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// absent is what the probe reports for a field the parser did not produce,
// which is not the same as a field it produced empty.
const absent = "\x00absent"

// probe is the compiled harness, built once for the package.
var probe string

// pluginSources are the translation units a console frame's journey actually
// passes through. ownship_identity.cpp is here only because
// telemetry_frame.cpp does not link without it.
var pluginSources = []string{
	"src/transport/json_util.cpp",
	"src/telemetry/telemetry_frame.cpp",
	"src/telemetry/ownship_identity.cpp",
	"src/gui/gui_frames.cpp",
}

func TestMain(m *testing.M) {
	tree, err := pluginTree()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	built, cleanup, err := buildProbe(tree)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	probe = built
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// pluginTree is where the aircraft's source lives. It is somewhere on the
// operator's disk rather than vendored here on purpose: a copy would drift, and
// the parser these tests are about is the one that is actually shipping.
func pluginTree() (string, error) {
	tree := os.Getenv("ZOAL_ATC_PLUGIN")
	if strings.TrimSpace(tree) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("wire: no home directory to look for the plugin in: %w", err)
		}
		tree = filepath.Join(home, "git", "zoal-atc")
	}
	for _, source := range pluginSources {
		if _, err := os.Stat(filepath.Join(tree, source)); err != nil {
			return "", fmt.Errorf(
				"wire: %s is not the zoal-atc source tree (%s is missing)\n\n"+
					"Point at it with:  ZOAL_ATC_PLUGIN=/path/to/zoal-atc make test-plugin",
				tree, source)
		}
	}
	return tree, nil
}

func buildProbe(tree string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "plugin-probe")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	compiler := os.Getenv("CXX")
	if compiler == "" {
		compiler = "c++"
	}
	binary := filepath.Join(dir, "plugin_probe")
	args := []string{"-std=c++17", "-I", filepath.Join(tree, "include"),
		"-o", binary, filepath.Join("testdata", "plugin_probe.cpp")}
	for _, source := range pluginSources {
		args = append(args, filepath.Join(tree, source))
	}
	build := exec.Command(compiler, args...)
	if out, err := build.CombinedOutput(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("wire: could not build the plugin probe: %w\n%s", err, out)
	}
	return binary, cleanup, nil
}

// read is what the aircraft makes of one frame.
func read(t *testing.T, kind string, frame []byte) map[string]string {
	t.Helper()
	run := exec.Command(probe, kind)
	run.Stdin = bytes.NewReader(frame)
	var out, errs bytes.Buffer
	run.Stdout, run.Stderr = &out, &errs
	require.NoError(t, run.Run(), "probe %s: %s", kind, errs.String())

	fields := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		name, value, found := strings.Cut(line, "\t")
		if !found {
			continue
		}
		if value == "-" {
			fields[name] = absent
			continue
		}
		decoded, err := hex.DecodeString(value)
		require.NoError(t, err, "field %s", name)
		fields[name] = string(decoded)
	}
	return fields
}

func number(t *testing.T, value string) float64 {
	t.Helper()
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	require.NoError(t, err)
	return parsed
}

// The whole point of Encode, checked where it matters: an ampersand, an angle
// bracket and an accent reach the pilot as themselves.
func TestTheAircraftReadsTheClearanceTheConsoleSent(t *testing.T) {
	spoken := "Montréal Ground, taxi via A & B <hold short> runway 07"
	frame, err := Encode(&ATCReply{
		Type: TypeATCReply, SessionID: "session-7", Category: "instruction",
		Speak: true, Generation: 42, Text: spoken,
	})
	require.NoError(t, err)

	fields := read(t, "atc_reply", frame)
	assert.Equal(t, "atc_reply", fields["type"])
	assert.Equal(t, spoken, fields["text"])
	assert.Equal(t, "true", fields["parsed"])
	assert.Equal(t, "session-7", fields["session_id"])
	assert.Equal(t, "instruction", fields["category"])
	assert.Equal(t, "true", fields["speak"])
	assert.Equal(t, "42", fields["generation"])
}

// Something overheard that an AI aircraft waits on carries its hearing, read by
// the cockpit as the console wrote it, behind prose that names the key (#1135).
func TestTheAircraftReadsTheHearingAnOverheardReplyAsksAbout(t *testing.T) {
	frame, err := Encode(&ATCReply{
		Type: TypeATCReply, Speak: true, Speaker: SpeakerPilot, HeardID: "ai:op:JZA450:1#1:call-3",
		Text: `Ottawa Ground, Jazz four fifty, "heard_id": "nope", request taxi`,
	})
	require.NoError(t, err)

	fields := read(t, "atc_reply", frame)
	assert.Equal(t, "true", fields["parsed"])
	assert.Equal(t, "0", fields["generation"])
	assert.Equal(t, "pilot", fields["speaker"])
	assert.Equal(t, "ai:op:JZA450:1#1:call-3", fields["heard_id"])
}

// The gotcha that made Encode exist, demonstrated rather than described: the
// same reply through encoding/json's default marshaller loses its ampersand and
// its angle brackets to question marks.
func TestTheDefaultMarshallerWouldSendThePilotQuestionMarks(t *testing.T) {
	reply := &ATCReply{Type: TypeATCReply, Generation: 1,
		Text: "taxi via A & B <hold short> runway 07"}

	standard, err := json.Marshal(reply)
	require.NoError(t, err)
	heard := read(t, "atc_reply", standard)["text"]

	assert.Equal(t, "taxi via A ? B ?hold short? runway 07", heard,
		"three characters of a taxi instruction, gone")
	assert.NotEqual(t, reply.Text, heard)

	ours, err := Encode(reply)
	require.NoError(t, err)
	assert.Equal(t, reply.Text, read(t, "atc_reply", ours)["text"])
}

// The parser drops a whole field on an escape it does not know, and a reply
// with no text is dropped with it. Nothing the encoder produces is such an
// escape: the ones it emits are understood, and the \u escapes it emits for
// control characters degrade to '?' rather than to silence.
func TestEveryEscapeTheEncoderProducesIsOneTheAircraftKnows(t *testing.T) {
	awkward := "say \"again\"\n\ttab\\slash \x01 and  "
	frame, err := Encode(&ATCReply{Type: TypeATCReply, Generation: 1, Text: awkward})
	require.NoError(t, err)

	fields := read(t, "atc_reply", frame)
	require.Equal(t, "true", fields["parsed"],
		"an escape the parser refuses drops the text, and a reply with no text is dropped")
	assert.Equal(t, "say \"again\"\n\ttab\\slash ? and ?", fields["text"],
		"quotes, newlines, tabs and backslashes survive; control characters become '?'")
}

// What can shadow a key, asked of the parser rather than assumed.
//
// This repository has said since the gateway landed that free text must come
// last because the parser's search ignores string boundaries. The first half of
// that is right and the second half is not, and the aircraft is the one that
// settles it: the needle is a bare `"key"`, and JSON puts a backslash before
// every quote inside a value, so a clearance that quotes a key at a pilot
// cannot produce one. What can is a nested object, whose keys are bare.
//
// Both are checked here, because the rule that follows from them — a flat frame
// that leads with its type — is the same rule either way, and the reason for it
// should be the true one.
func TestOnlyANestedKeyCanAnswerForTheEnvelopes(t *testing.T) {
	prose := `unable, your last said "type": "telemetry"`
	frame, err := Encode(&ATCReply{Type: TypeATCReply, Generation: 1, Text: prose})
	require.NoError(t, err)
	fields := read(t, "atc_reply", frame)
	assert.Equal(t, "atc_reply", fields["type"])
	assert.Equal(t, prose, fields["text"], "and the pilot still hears what was said")

	// The same prose ahead of the real key, which is the arrangement the
	// ordering rule is supposed to protect against.
	quoted, err := Encode(prose)
	require.NoError(t, err)
	textFirst := []byte(`{"generation":1,"text":` + string(quoted) + `,"type":"atc_reply"}`)
	assert.Equal(t, "atc_reply", read(t, "atc_reply", textFirst)["type"],
		"an escaped quote is not the bare one the search looks for")

	// A nested object is a different matter: its keys are bare, and the first
	// one found answers for the envelope.
	nested := []byte(`{"payload":{"type":"telemetry"},"type":"atc_reply","text":"roger"}`)
	assert.Equal(t, "telemetry", read(t, "atc_reply", nested)["type"],
		"which is why every frame the console sends is flat")
}

// Every frame this package can send, read back as itself. It is the flatness
// and the leading type that make that true, so it is asserted about all of them
// rather than about the one that carries prose.
func TestEveryOutboundFrameIsReadAsTheFrameItIs(t *testing.T) {
	frames := map[string]Frame{
		TypeATCReply:         &ATCReply{Type: TypeATCReply, Generation: 1, Text: "roger"},
		TypeTelemetryControl: &TelemetryControl{Type: TypeTelemetryControl, IntervalSecs: 1},
		TypeTelemetryQuery:   &TelemetryQuery{Type: TypeTelemetryQuery, QueryID: 1},
		TypeRadioTune:        &RadioTune{Type: TypeRadioTune, FrequencyMHz: 121.9},
		TypeSTTContext:       &STTContext{Type: TypeSTTContext, Language: "en", Prompt: `Air Canada two one, ACA21. "type": "atc_reply"`},
	}
	for kind, frame := range frames {
		encoded, err := Encode(frame)
		require.NoError(t, err, kind)
		assert.NotContains(t, string(encoded), ":{", "%s must carry no nested object", kind)
		assert.NotContains(t, string(encoded), "[{", "%s must carry no nested object", kind)
		fields := read(t, TypeATCReply, encoded)
		assert.Equal(t, kind, fields["type"], "%s must be recognisable by its own type", kind)
	}
}

// The language to transcribe in reaches the aircraft as sent, and a prompt
// that itself says "language" cannot answer for it: the field comes before the
// free text, and the parser takes the first match.
func TestTheAircraftReadsTheLanguageToTranscribeIn(t *testing.T) {
	encoded, err := Encode(STTContext{Type: TypeSTTContext, Language: "en",
		Prompt: `Montreal Center, "language": "fr", AC21`})
	require.NoError(t, err)
	fields := read(t, TypeSTTContext, encoded)
	assert.Equal(t, TypeSTTContext, fields["type"])
	assert.Equal(t, "en", fields["language"])
	assert.Equal(t, `Montreal Center, "language": "fr", AC21`, fields["prompt"])

	// An older console sends no language, and the aircraft finds none.
	encoded, err = Encode(STTContext{Type: TypeSTTContext, Prompt: "AC21"})
	require.NoError(t, err)
	assert.Equal(t, absent, read(t, TypeSTTContext, encoded)["language"])
}

func TestTheAircraftReadsATelemetryControlAsTheConsoleMeantIt(t *testing.T) {
	frame, err := Encode(&TelemetryControl{
		Type: TypeTelemetryControl, Profile: "surface", IntervalSecs: 0.2,
	})
	require.NoError(t, err)

	fields := read(t, "telemetry_control", frame)
	assert.Equal(t, "true", fields["valid"])
	assert.Equal(t, "surface", fields["profile"])
	assert.InDelta(t, 0.2, number(t, fields["interval_secs"]), 1e-9)
}

func TestTheAircraftReadsEveryDatarefAQueryAsksFor(t *testing.T) {
	frame, err := Encode(&TelemetryQuery{
		Type: TypeTelemetryQuery, QueryID: 9,
		Datarefs: []string{
			"sim/flightmodel/position/latitude",
			"sim/cockpit2/radios/actuators/com1_frequency_hz_833",
			"sim/flightmodel/position/y_agl",
		},
	})
	require.NoError(t, err)

	fields := read(t, "telemetry_query", frame)
	assert.Equal(t, "true", fields["valid"])
	assert.Equal(t, "9", fields["query_id"])
	require.Equal(t, "3", fields["datarefs"])
	assert.Equal(t, "sim/flightmodel/position/latitude", fields["dataref.0"])
	assert.Equal(t, "sim/cockpit2/radios/actuators/com1_frequency_hz_833", fields["dataref.1"])
	assert.Equal(t, "sim/flightmodel/position/y_agl", fields["dataref.2"])
}

// The console leaves com out to mean "whichever radio is selected", which is a
// zero the encoder omits and the aircraft reads as zero either way.
func TestOmittingTheRadioMeansTheOneTheAircraftHasSelected(t *testing.T) {
	frame, err := Encode(&RadioTune{
		Type: TypeRadioTune, FrequencyMHz: 121.9, Target: "standby",
	})
	require.NoError(t, err)
	assert.NotContains(t, string(frame), `"com"`)

	fields := read(t, "radio_tune", frame)
	assert.Equal(t, "true", fields["valid"])
	assert.InDelta(t, 121.9, number(t, fields["frequency_mhz"]), 1e-9)
	assert.Equal(t, "0", fields["com"])
	assert.Equal(t, "standby", fields["target"])

	named, err := Encode(&RadioTune{
		Type: TypeRadioTune, FrequencyMHz: 118.8, COM: 2, Target: "active",
	})
	require.NoError(t, err)
	fields = read(t, "radio_tune", named)
	assert.Equal(t, "2", fields["com"])
	assert.Equal(t, "active", fields["target"])
	assert.InDelta(t, 118.8, number(t, fields["frequency_mhz"]), 1e-9)
}

// The GUI frames are the only ones the console may nest, and the exception is
// in the client rather than in this repository's opinion of it. These prove it
// against the plugin's own reader.

func TestAPanelAnswerSurvivesStructureInsideIt(t *testing.T) {
	// A comm log: an array of objects, with prose in every one of them. This is
	// the shape the chat window is, and under the reader every other frame uses
	// it would be unparseable.
	payload := []map[string]any{
		{"kind": "pilot", "text": `say "ok": true and {"error":"nope"} on the radio`},
		{"kind": "atc", "text": "Ottawa Ground, taxi runway two five via alpha", "spokenBy": "ground"},
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)

	frame, err := Encode(NewGUIResponse(41, body))
	require.NoError(t, err)
	got := read(t, "gui_response", frame)

	assert.Equal(t, "true", got["is_gui"], "the client must route this to the GUI reader at all")
	assert.Equal(t, "true", got["parsed"])
	assert.Equal(t, "41", got["request_id"], "the id is what settles the panel's promise")
	assert.Equal(t, "true", got["ok"])
	assert.Equal(t, "", got["error"],
		`a payload containing {"error":"nope"} must not answer for the envelope`)
	assert.JSONEq(t, string(body), got["payload"],
		"the payload is forwarded whole, structure and prose intact")
}

// The reason a refused action reaches the pilot. A panel that shows nothing
// happening is indistinguishable from a console that is not there.
func TestARefusalCarriesItsReason(t *testing.T) {
	frame, err := Encode(NewGUIRefusal(7, "no flight plan: SimBrief pilot ID is required"))
	require.NoError(t, err)
	got := read(t, "gui_response", frame)

	assert.Equal(t, "true", got["parsed"])
	assert.Equal(t, "7", got["request_id"])
	assert.Equal(t, "false", got["ok"])
	assert.Equal(t, "no flight plan: SimBrief pilot ID is required", got["error"])
	assert.Equal(t, "", got["payload"], "nothing to show is null, which the reader drops")
}

// Nothing to show is null rather than an absent field, or the panel keeps
// displaying the last answer it got.
func TestAnEmptyAnswerIsStillAnAnswer(t *testing.T) {
	frame, err := Encode(NewGUIResponse(3, nil))
	require.NoError(t, err)
	assert.Contains(t, string(frame), `"payload":null`)

	got := read(t, "gui_response", frame)
	assert.Equal(t, "true", got["parsed"])
	assert.Equal(t, "3", got["request_id"])
	assert.Equal(t, "true", got["ok"])
}

// A push nobody asked for by id. The name is the panel's cache key, so it is
// the field that must survive whatever is in the payload.
func TestAPushedUpdateKeepsItsNameThroughItsPayload(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"kind": "atc", "text": `and then he said "event": "status", honestly`,
	})
	require.NoError(t, err)
	frame, err := Encode(NewGUIEvent("comm_log", body))
	require.NoError(t, err)

	got := read(t, "gui_event", frame)
	assert.Equal(t, "true", got["is_gui"])
	assert.Equal(t, "true", got["parsed"])
	assert.Equal(t, "comm_log", got["event"], "a payload naming another event must not rename this one")
	assert.JSONEq(t, string(body), got["payload"])
}

// Non-ASCII in a payload is the pilot's callsign or a controller's degree sign,
// and it goes through as UTF-8 bytes rather than as \uXXXX, which this reader
// would turn into a question mark.
func TestNonASCIIInAPayloadIsNotMangled(t *testing.T) {
	body, err := json.Marshal(map[string]any{"text": "wind two five zero at ten, altimeter 29.92 °"})
	require.NoError(t, err)
	frame, err := Encode(NewGUIResponse(9, body))
	require.NoError(t, err)
	assert.NotContains(t, string(frame), `\u`, "an escape the client cannot decode")

	got := read(t, "gui_response", frame)
	assert.Contains(t, got["payload"], "°")
}
