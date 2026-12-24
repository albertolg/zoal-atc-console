package wire

// Audio constants the client hardcodes into every audio_start. They are here so
// the console can assert them rather than assume them: a client that starts
// sending something else should be noticed, not silently transcoded.
const (
	AudioSampleRateHz = 16000
	AudioChannels     = 1
	AudioFormat       = "pcm_s16le"
)

// AudioStart opens a push-to-talk turn. Sequence is allocated by the aircraft
// and increments per PTT press, and is what groups the frames of one turn.
type AudioStart struct {
	Type         string `json:"type"`
	SessionID    string `json:"session_id"`
	Sequence     uint64 `json:"sequence"`
	SampleRateHz int    `json:"sample_rate_hz"`
	Channels     int    `json:"channels"`
	Format       string `json:"format"`
	// TransmitCOM and FrequencyHz are the radio the pilot keyed when the
	// button went down, read by the aircraft at that instant. The shipped
	// client sends neither, and the console stamps the freshest telemetry it
	// holds instead; a client that sends them is believed.
	TransmitCOM int    `json:"transmit_com,omitempty"`
	FrequencyHz uint64 `json:"frequency_hz,omitempty"`
}

func (*AudioStart) FrameType() string { return TypeAudioStart }

// AudioChunk carries signed 16-bit little-endian PCM in standard base64 — the
// +/ alphabet with = padding, not the URL-safe one.
//
// One chunk per turn today, which for a 30 second transmission is a single
// frame of roughly 1.3MB. The protocol allows many, so accumulate by Sequence
// until AudioEnd rather than assuming one.
type AudioChunk struct {
	Type        string `json:"type"`
	SessionID   string `json:"session_id"`
	Sequence    uint64 `json:"sequence"`
	PCM16Base64 string `json:"pcm16_base64"`
}

func (*AudioChunk) FrameType() string { return TypeAudioChunk }

// AudioEnd closes a turn. A turn with no chunk at all is legal: the client
// skips the chunk when the recorder produced no samples.
type AudioEnd struct {
	Type       string `json:"type"`
	SessionID  string `json:"session_id"`
	Sequence   uint64 `json:"sequence"`
	DurationMS uint64 `json:"duration_ms"`
}

func (*AudioEnd) FrameType() string { return TypeAudioEnd }

// AudioCancel abandons a turn: the pilot keyed for less than 250ms, or the
// recorder faulted. Whatever was accumulated for this sequence is discarded.
type AudioCancel struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Sequence  uint64 `json:"sequence"`
}

func (*AudioCancel) FrameType() string { return TypeAudioCancel }

// Transcript is a push-to-talk turn the aircraft transcribed itself, sent in
// place of its audio by a client that declared CapabilityLocalSTT. It closes a
// turn an audio_start opened, as audio_end would have.
//
// It is evidence, not interpretation: the words, how sure the recogniser was
// and what it ran, exactly as a console-side transcriber would report them.
type Transcript struct {
	Type       string           `json:"type"`
	SessionID  string           `json:"session_id"`
	Sequence   uint64           `json:"sequence"`
	DurationMS uint64           `json:"duration_ms"`
	Confidence float64          `json:"confidence"`
	NoSpeech   bool             `json:"no_speech,omitempty"`
	Model      string           `json:"model"`
	Words      []TranscriptWord `json:"words,omitempty"`
	Text       string           `json:"text"`
}

func (*Transcript) FrameType() string { return TypeTranscript }

// TranscriptWord is one recognised word and when in the turn it was said.
type TranscriptWord struct {
	Text       string  `json:"text"`
	StartMS    uint64  `json:"start_ms"`
	EndMS      uint64  `json:"end_ms"`
	Confidence float64 `json:"confidence"`
}
