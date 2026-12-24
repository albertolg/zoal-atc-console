package gateway_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// An aircraft that transcribes in the cockpit keys up, says which radio it
// keyed, and sends the words rather than the recording. The words enter where
// every transcript enters: one stt.completed, the turn's per-flight ordinal,
// and the radio the aircraft read when the button went down — certain, because
// the aircraft read it rather than the console guessing from telemetry.
func TestAnAircraftTranscriptEntersWhereEveryTranscriptEnters(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{TelemetryInterval: time.Nanosecond})
	a := f.mustDial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "talker",
		Capabilities: []string{wire.CapabilityLocalSTT}})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))
	assert.Equal(t, []string{wire.CapabilityLocalSTT}, connected.Capabilities)

	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 7,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
		TransmitCOM: 1, FrequencyHz: 121_875_000,
	})
	a.say(wire.Transcript{
		Type: wire.TypeTranscript, SessionID: "s1", Sequence: 7, DurationMS: 2400,
		Confidence: 0.91, Model: "ggml-small.en-q5_1",
		Words: []wire.TranscriptWord{{Text: "clearance", StartMS: 0, EndMS: 400, Confidence: 0.9}},
		Text:  "LaGuardia clearance, Delta 1616, IFR to DCA",
	})

	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	assert.NoError(t, completed.Validate())
	assert.Equal(t, turn.SourceAircraft, completed.Source)
	assert.Equal(t, "talker", completed.FlightID)
	assert.Equal(t, uint64(1), completed.Ordinal, "ordered with every other turn of the flight")
	assert.Equal(t, "LaGuardia clearance, Delta 1616, IFR to DCA", completed.Transcript.Text)
	assert.Equal(t, gateway.AircraftTranscriber, completed.Transcript.Provider)
	assert.Equal(t, "ggml-small.en-q5_1", completed.Transcript.Model)
	require.Len(t, completed.Transcript.Words, 1)

	assert.True(t, completed.Radio.Certain, "the aircraft read the radio it keyed")
	assert.Equal(t, 1, completed.Radio.TransmitCOM)
	assert.Equal(t, uint64(121_875_000), uint64(completed.Radio.FrequencyHz))
}

// A turn the aircraft heard nothing in is reported as silence, which routing
// drops, rather than as an empty transmission a controller has to interpret.
func TestASilentAircraftTranscriptIsSilence(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "quiet",
		Capabilities: []string{wire.CapabilityLocalSTT}})
	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 1,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
		TransmitCOM: 1, FrequencyHz: 121_875_000,
	})
	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 1,
		DurationMS: 900, Model: "m", NoSpeech: true})

	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	assert.NoError(t, completed.Validate())
	assert.True(t, completed.Transcript.NoSpeech)
	assert.Empty(t, completed.Transcript.Text)
}
