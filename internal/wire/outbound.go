package wire

import (
	"encoding/json"
	"fmt"
	"math"
)

// Frames the console sends to an aircraft.
//
// Field order in these structs is the wire order, and it is load-bearing: the
// client finds a field by searching for `"key":` from the start of the document
// and taking the first hit, without regard for nesting or string boundaries. So
// "type" goes first, and any free-text field that could contain something
// resembling a key goes last. See the package comment.
const (
	TypeATCReply         = "atc_reply"
	TypeTelemetryControl = "telemetry_control"
	TypeTelemetryQuery   = "telemetry_query"
	TypeRadioTune        = "radio_tune"
	TypeGUIResponse      = "gui_response"
	TypeGUIEvent         = "gui_event"
	TypeSTTContext       = "stt_context"
)

// Reply categories. Only these two preempt speech already playing; every other
// category waits its turn.
const (
	CategorySafetyAlert         = "safety_alert"
	CategoryEmergencyAssistance = "emergency_assistance"
)

// ATCReply is a transmission for the pilot.
//
// Text is required: a reply without it is dropped whole by the client, silently.
// It is last in the struct on purpose — it is the one field carrying arbitrary
// prose, and a reply reading `... say "generation": 5 ...` must not shadow the
// real generation key.
//
// Generation must be non-zero for the aircraft to acknowledge delivery at all;
// a zero generation suppresses the SpeakAck entirely.
//
// Voice is additive: which of the cockpit's voices says it, numbered from one,
// stable per station so Ground and Tower sound like two people. A client that
// predates it never looks for the key, and zero — omitted — is the cockpit's
// own default voice.
//
// FrequencyHz is additive too: the channel the controller transmitted on, so
// a cockpit with two radios plays it through the one tuned there, as a real
// receiver would. Zero, omitted, leaves the choice to the cockpit.
type ATCReply struct {
	Type        string `json:"type"`
	SessionID   string `json:"session_id,omitempty"`
	Category    string `json:"category,omitempty"`
	Speak       bool   `json:"speak"`
	Generation  uint64 `json:"generation"`
	Voice       int    `json:"voice,omitempty"`
	FrequencyHz uint64 `json:"frequency_hz,omitempty"`
	// Speaker is who is talking when it is not a controller: SpeakerPilot is
	// another aircraft's call, overheard, which the cockpit says in a pilot's
	// voice with no station label. Additive: absent is a controller, and a
	// client that does not read it says the words in the voice it was sent.
	Speaker string `json:"speaker,omitempty"`
	// HeardID names something overheard that the console waits on every real
	// pilot to have heard (#1135): another aircraft's call, or a controller's
	// transmission to one. A cockpit answers it with a speak_ack carrying the
	// same heard_id once it has played, or will not. Additive, and sent only to
	// a client that declared CapabilityHeardAck; a reply with a generation
	// never carries one.
	HeardID string `json:"heard_id,omitempty"`
	// Language is the language Text is in, an ISO 639-1 code, so the cockpit
	// reads it with that language's pronunciation. Absent for English, which
	// is what a client that does not read the field speaks.
	Language string `json:"language,omitempty"`
	Text     string `json:"text"`
}

func (*ATCReply) FrameType() string { return TypeATCReply }

// SpeakerPilot is an atc_reply that is another aircraft's call.
const SpeakerPilot = "pilot"

// TelemetryControl commands the position-report interval.
//
// The console does not currently send this. The client's own fallback is
// already phase-aware — 5Hz on the surface, 2Hz below 5000ft AGL, 1Hz enroute —
// and a flat commanded rate is worse than that everywhere. The frame exists so
// the ATC brain can command a rate when it has a reason to.
//
// Profile is logged by the client and otherwise ignored: only IntervalSecs
// governs. A value of zero or less means "unset", and returns the aircraft to
// its local policy.
type TelemetryControl struct {
	Type         string  `json:"type"`
	Profile      string  `json:"profile,omitempty"`
	IntervalSecs float64 `json:"interval_secs"`
}

func (*TelemetryControl) FrameType() string { return TypeTelemetryControl }

// TelemetryQuery reads arbitrary datarefs. Only scalars can be answered;
// anything unreadable, non-scalar or unknown is omitted from the result rather
// than reported, so there is no error path — compare the keys you asked for
// against the keys you got.
type TelemetryQuery struct {
	Type     string   `json:"type"`
	QueryID  uint64   `json:"query_id"`
	Datarefs []string `json:"datarefs"`
}

func (*TelemetryQuery) FrameType() string { return TypeTelemetryQuery }

// VHF COM band, inclusive. The client validates against exactly this and
// silently discards a RadioTune outside it, so the console checks before
// sending rather than wondering later why nothing happened.
const (
	VHFMinMHz = 118.0
	VHFMaxMHz = 136.975
)

// RadioTune sets a COM frequency. There is no response frame: the effect shows
// up in the next Telemetry frame's com*_freq_mhz fields.
//
// Target is "active" or "standby", and anything that is not exactly "active" is
// taken as standby. COM is 1 or 2, or 0 for whichever radio is selected.
type RadioTune struct {
	Type         string  `json:"type"`
	FrequencyMHz float64 `json:"frequency_mhz"`
	COM          int     `json:"com,omitempty"`
	Target       string  `json:"target,omitempty"`
}

func (*RadioTune) FrameType() string { return TypeRadioTune }

// Validate reports whether the aircraft will act on this command. Out-of-band
// frequencies are discarded silently on the far side, so catching it here is
// the difference between an error and a mystery.
func (r *RadioTune) Validate() error {
	if math.IsNaN(r.FrequencyMHz) || r.FrequencyMHz < VHFMinMHz || r.FrequencyMHz > VHFMaxMHz {
		return fmt.Errorf("wire: frequency %.3f MHz is outside the VHF band %.1f-%.3f",
			r.FrequencyMHz, VHFMinMHz, VHFMaxMHz)
	}
	return nil
}

// DecodeToAircraft unmarshals a frame the console sent.
//
// The console itself never needs this — it writes these frames rather than
// reading them. It exists for the aircraft side of the protocol: the synthetic
// aircraft the console flies, and any test that has to check what the console
// actually put on the wire rather than what it meant to.
func DecodeToAircraft(data []byte) (Frame, error) {
	return decode(data, toAircraft)
}

// toAircraft is an empty frame of a type the console sends, or nil for any other.
func toAircraft(kind string) Frame {
	switch kind {
	case TypeATCReply:
		return &ATCReply{}
	case TypeTelemetryControl:
		return &TelemetryControl{}
	case TypeTelemetryQuery:
		return &TelemetryQuery{}
	case TypeRadioTune:
		return &RadioTune{}
	case TypeGUIResponse:
		return &GUIResponse{}
	case TypeGUIEvent:
		return &GUIEvent{}
	case TypeSTTContext:
		return &STTContext{}
	case TypeTaxiRoute:
		return &TaxiRoute{}
	case TypeTraffic:
		return &Traffic{}
	}
	return nil
}

// The two GUI frames are the exception to the field-order rule above, and the
// exception is in the client rather than here.
//
// Every other outbound frame is read with a substring search that ignores
// nesting, which is why they are flat and lead with "type". The client routes a
// frame whose type begins "gui_" to a different reader first, and that one
// walks the object's top-level keys properly and steps over a nested value
// whole. So these two may carry structure, and only they may.
//
// What still applies is the escape handling, because both readers share it: a
// \uXXXX escape decodes to a literal '?' and any other unrecognised escape
// drops the field. That reaches the top-level strings here — the type and the
// error — and not the payload, which the client forwards to the panel verbatim
// and never parses. Error text is therefore kept plain and last.

// GUIResponse answers exactly one GUIRequest, correlated by its id.
//
// A response the panel cannot correlate is dropped by the client, so the id
// matters more than the answer: an action that failed still needs one, or the
// panel waits forever for a promise nothing will settle.
type GUIResponse struct {
	Type      string          `json:"type"`
	RequestID uint64          `json:"request_id"`
	OK        bool            `json:"ok"`
	Payload   json.RawMessage `json:"payload"`
	Error     string          `json:"error,omitempty"`
}

func (*GUIResponse) FrameType() string { return TypeGUIResponse }

// NewGUIResponse answers a request. A nil payload is sent as JSON null, which
// is what the client expects for "nothing to show" — an absent payload would
// leave it holding the previous answer.
func NewGUIResponse(requestID uint64, payload json.RawMessage) *GUIResponse {
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	return &GUIResponse{Type: TypeGUIResponse, RequestID: requestID, OK: true, Payload: payload}
}

// NewGUIRefusal answers a request that could not be served. The reason travels
// to the panel, because a pilot who typed something and saw nothing happen has
// no other way to find out why.
func NewGUIRefusal(requestID uint64, reason string) *GUIResponse {
	return &GUIResponse{
		Type: TypeGUIResponse, RequestID: requestID, OK: false,
		Payload: json.RawMessage("null"), Error: reason,
	}
}

// GUIEvent is an update the console pushes without being asked. The name is the
// panel's cache key and the branch its JavaScript takes, so an unnamed event is
// deliverable to nothing and is dropped by the client.
type GUIEvent struct {
	Type    string          `json:"type"`
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
}

func (*GUIEvent) FrameType() string { return TypeGUIEvent }

// NewGUIEvent pushes one named update.
func NewGUIEvent(name string, payload json.RawMessage) *GUIEvent {
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	return &GUIEvent{Type: TypeGUIEvent, Event: name, Payload: payload}
}

// STTContext is what a client that transcribes for itself should transcribe
// in the context of: the console's prompt for this flight, built from the
// callsign, the stations the pilot can call, the places and runways and the
// filed route. It is sent only to a client that declared CapabilityLocalSTT,
// and again whenever it changes.
//
// Language is the language to transcribe in, an ISO 639-1 code ("en"). It is
// an additive field: a client that does not read it transcribes as it did, in
// English. Prompt is free text, so it is last.
type STTContext struct {
	Type     string `json:"type"`
	Language string `json:"language,omitempty"`
	Prompt   string `json:"prompt"`
}

func (*STTContext) FrameType() string { return TypeSTTContext }
