package wire

import (
	"encoding/json"
)

// Frame is one decoded message from an aircraft.
type Frame interface {
	FrameType() string
}

// Frame type strings, aircraft to console.
const (
	TypeHello                = "hello"
	TypeTelemetry            = "telemetry"
	TypeTelemetryQueryResult = "telemetry_query_result"
	TypeSpeakAck             = "speak_ack"
	TypeAudioStart           = "audio_start"
	TypeAudioChunk           = "audio_chunk"
	TypeAudioEnd             = "audio_end"
	TypeAudioCancel          = "audio_cancel"
	TypeWeatherMETAR         = "weather_metar"
	TypeGUIRequest           = "gui_request"
	TypeGUISubscribe         = "gui_subscribe"
	TypeTranscript           = "transcript"
)

// Capabilities a client may declare in its hello. A console offers a client
// only what it declared it can use, which is how a frame is added to this
// protocol without an older client ever being sent one.
const (
	// CapabilityLocalSTT is a client that transcribes push-to-talk itself and
	// sends a transcript frame in place of the audio.
	CapabilityLocalSTT = "local_stt"
	// CapabilityVoiceCatalogue is a client that speaks the voice catalogue:
	// Kokoro's 54 speakers and the first blends after them, voices up to 72.
	// A client without it has the 28 English voices.
	CapabilityVoiceCatalogue = "voice_catalogue_2"
	// CapabilityVoiceCatalogue3 is the same catalogue up to voice 77, with five
	// more Italian blends. A client that declares it declares the one above too.
	CapabilityVoiceCatalogue3 = "voice_catalogue_3"
	// CapabilityHeardAck is a client that says when it has finished playing
	// something overheard on the party line (ATCReply.HeardID), so an AI
	// aircraft on the channel waits for it to be heard (#1135).
	CapabilityHeardAck = "heard_ack_v1"
)

// Hello introduces an installation. It is the first frame of every connection,
// including every reconnect, and there is no acknowledgement for it.
//
// A client with no client_id sends no hello at all, so the first frame on a
// connection may equally be telemetry or audio_start.
type Hello struct {
	Type       string `json:"type"`
	Protocol   int    `json:"protocol"`
	ClientID   string `json:"client_id"`
	SimbriefID string `json:"simbrief_id,omitempty"`
	// Capabilities are what this client can do beyond the shipped protocol.
	// Absent from every client that predates them.
	Capabilities []string `json:"capabilities,omitempty"`
	// Language is the language the pilot chose to be answered in, an ISO 639-1
	// code ("es", "fr", "it"). Absent from every client that predates it, and
	// English where absent. Only the console's replies change language: the
	// pilot still speaks and types in English.
	Language string `json:"language,omitempty"`
}

func (*Hello) FrameType() string { return TypeHello }

// GUIRequest is one action from the in-sim panel, awaiting an answer.
//
// No GUI frame carries a flight ID. A request belongs to the socket it arrived
// on, which is what makes "the panel may ask about my session, and may not name
// another flight and be given it" true by construction rather than by a check
// somebody has to remember to write.
//
// Payload is whatever the action takes, kept raw here because the frame is a
// transport and the shape belongs to the action.
type GUIRequest struct {
	Type      string          `json:"type"`
	RequestID uint64          `json:"request_id"`
	Action    string          `json:"action"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

func (*GUIRequest) FrameType() string { return TypeGUIRequest }

// GUISubscribe asks for the initial snapshots and the event stream. The client
// re-sends it on every reconnect, because the console holds no memory of a
// socket that went away.
type GUISubscribe struct {
	Type      string   `json:"type"`
	RequestID uint64   `json:"request_id"`
	Topics    []string `json:"topics"`
}

func (*GUISubscribe) FrameType() string { return TypeGUISubscribe }

// TelemetryQueryResult answers a TelemetryQuery. Datarefs that could not be
// read, or that are not scalar, are omitted rather than reported, so Values may
// hold fewer keys than the query asked for and may be empty.
type TelemetryQueryResult struct {
	Type    string             `json:"type"`
	QueryID uint64             `json:"query_id"`
	Values  map[string]float64 `json:"values"`
}

func (*TelemetryQueryResult) FrameType() string { return TypeTelemetryQueryResult }

// SpeakAck reports what the aircraft did with an ATCReply. It is deferred: for
// a spoken reply it arrives when the audio has played, not on receipt, and OK
// is false whenever the pilot did not hear it — the voices were not loaded,
// synthesis failed or was late, or the radio would not play it. No ack is ever
// sent for a reply whose generation was zero, except one carrying a heard_id
// (ATCReply.HeardID), which a CapabilityHeardAck client answers with a
// generation of zero and the same heard_id.
type SpeakAck struct {
	Type                string `json:"type"`
	SessionID           string `json:"session_id"`
	Generation          uint64 `json:"generation"`
	OK                  bool   `json:"ok"`
	SpeechAPI           string `json:"speech_api"`
	SpeechAPICalled     bool   `json:"speech_api_called"`
	AckBasis            string `json:"ack_basis"`
	PluginQueueMS       uint64 `json:"plugin_queue_ms"`
	EstimatedDurationMS uint64 `json:"estimated_duration_ms"`
	SpeechElapsedMS     uint64 `json:"speech_elapsed_ms"`
	HeardID             string `json:"heard_id,omitempty"`
}

func (*SpeakAck) FrameType() string { return TypeSpeakAck }

// WeatherMETAR carries the entire newest metar-*.txt from the sim's real
// weather directory, not one station's observation. It arrives on airport
// change and then every ten minutes.
type WeatherMETAR struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (*WeatherMETAR) FrameType() string { return TypeWeatherMETAR }

// Unknown is a frame whose type this console does not implement. Decode returns
// it rather than an error: an aircraft newer than the console is a thing to log
// and carry on from, not a connection to drop.
type Unknown struct {
	Type string
	Raw  json.RawMessage
}

func (u *Unknown) FrameType() string { return u.Type }

// DecodeFromAircraft identifies a frame an aircraft sent and unmarshals it.
// This is the console's direction; DecodeToAircraft in outbound.go is the other.
func DecodeFromAircraft(data []byte) (Frame, error) {
	return decode(data, fromAircraft)
}

// fromAircraft is an empty frame of a type an aircraft sends, or nil for any other.
func fromAircraft(kind string) Frame {
	switch kind {
	case TypeHello:
		return &Hello{}
	case TypeTelemetry:
		return &Telemetry{}
	case TypeTelemetryQueryResult:
		return &TelemetryQueryResult{}
	case TypeSpeakAck:
		return &SpeakAck{}
	case TypeAudioStart:
		return &AudioStart{}
	case TypeAudioChunk:
		return &AudioChunk{}
	case TypeAudioEnd:
		return &AudioEnd{}
	case TypeAudioCancel:
		return &AudioCancel{}
	case TypeWeatherMETAR:
		return &WeatherMETAR{}
	case TypeGUIRequest:
		return &GUIRequest{}
	case TypeGUISubscribe:
		return &GUISubscribe{}
	case TypeTranscript:
		return &Transcript{}
	}
	return nil
}
