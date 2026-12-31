package wire

// The traffic frame: everything near an aircraft, other pilots and the
// console's own AI aircraft, for a client to draw. Contract in
// ~/git/zoal-mp/docs/protocol.md.
//
// It may nest because it is sent only to a client that declared
// CapabilityTraffic, which reads the targets array element by element
// (json_raw_field + json_array_elements) and never looks for a target key in
// the envelope. The envelope still leads with "type", and its scalar keys come
// before the array so the flat search finds them first.
const (
	TypeTraffic = "traffic"

	// CapabilityTraffic is a client that draws the traffic frame.
	CapabilityTraffic = "traffic_v1"

	// CapabilityTrafficFar is a traffic client that draws only the aircraft
	// near it and keeps the rest for its TCAS and its traffic list. It is
	// sent every aircraft flown around it, out to where one it hears is let
	// go; a client without it is sent only what is near enough to draw.
	CapabilityTrafficFar = "traffic_far_v1"

	// CapabilityDatalink is a client that takes a clearance by datalink, as the
	// console's own AI cockpits do (docs/architecture/traffic-flow.md, 1).
	CapabilityDatalink = "datalink_v1"

	TrafficKindParticipant = "participant"
	TrafficKindAI          = "ai"
)

// Light bits shared by the traffic frame and the telemetry render fields.
const (
	LightNav     uint32 = 1 << 0
	LightBeacon  uint32 = 1 << 1
	LightStrobe  uint32 = 1 << 2
	LightTaxi    uint32 = 1 << 3
	LightLanding uint32 = 1 << 4
)

// Traffic is the frame. Removed lists track ids that are gone; a target merely
// absent from Targets is not removed, because a frame may be partial.
type Traffic struct {
	Type         string            `json:"type"`
	Seq          uint64            `json:"seq"`
	ServerTimeMs int64             `json:"server_time_ms"`
	Targets      []TrafficAircraft `json:"targets"`
	Removed      []string          `json:"removed"`
}

func (*Traffic) FrameType() string { return TypeTraffic }

// NewTraffic fills the type and never leaves an array nil, so the client sees
// [] rather than null.
func NewTraffic(seq uint64, serverTimeMs int64, targets []TrafficAircraft, removed []string) *Traffic {
	if targets == nil {
		targets = []TrafficAircraft{}
	}
	if removed == nil {
		removed = []string{}
	}
	return &Traffic{Type: TypeTraffic, Seq: seq, ServerTimeMs: serverTimeMs, Targets: targets, Removed: removed}
}

// TrafficAircraft is one target, in wire order: identity keys, the time the
// state was true, numbers, then free text last.
type TrafficAircraft struct {
	ID               string  `json:"id"`
	Kind             string  `json:"kind"`
	TMs              int64   `json:"t_ms"`
	ModeS            uint32  `json:"mode_s"`
	LatDeg           float64 `json:"lat_deg"`
	LonDeg           float64 `json:"lon_deg"`
	AltFtMSL         float64 `json:"alt_ft_msl"`
	HeadingDeg       float64 `json:"heading_deg"`
	PitchDeg         float64 `json:"pitch_deg"`
	RollDeg          float64 `json:"roll_deg"`
	GroundspeedKts   float64 `json:"groundspeed_kts"`
	VerticalSpeedFPM float64 `json:"vertical_speed_fpm"`
	TrackDeg         float64 `json:"track_deg"`
	OnGround         bool    `json:"on_ground"`
	Gear             float64 `json:"gear"`
	Flaps            float64 `json:"flaps"`
	Speedbrake       float64 `json:"speedbrake"`
	Thrust           float64 `json:"thrust"`
	Lights           uint32  `json:"lights"`
	// RenderDelayMs is how far behind its own clock the cockpit draws this
	// target: 0 for an AI aircraft, whose samples arrive ahead of time, and
	// the smoothing delay for a real pilot's, which arrive late
	// (docs/architecture/traffic.md, "Drawing"). Additive: a client that
	// predates it draws every target at its own delay.
	RenderDelayMs int64  `json:"render_delay_ms"`
	ICAOType      string `json:"icao_type"`
	Airline       string `json:"airline"`
	Livery        string `json:"livery"`
	// Destination is the field the aircraft filed to, for its tag: the
	// callsign already says who operates it. Additive and empty where
	// nothing was filed; a client that predates it ignores it.
	Destination string `json:"destination"`
	Callsign    string `json:"callsign"`
}

// Render is what a client that draws traffic adds to its own telemetry so
// others can draw it: attitude, configuration, lights and livery. Every field
// is additive and optional; a client that predates them sends none.
type Render struct {
	TrackDeg   *float64 `json:"track_deg,omitempty"`
	PitchDeg   *float64 `json:"pitch_deg,omitempty"`
	RollDeg    *float64 `json:"roll_deg,omitempty"`
	Gear       *float64 `json:"gear,omitempty"`
	Flaps      *float64 `json:"flaps,omitempty"`
	Speedbrake *float64 `json:"speedbrake,omitempty"`
	Thrust     *float64 `json:"thrust,omitempty"`
	Lights     *uint32  `json:"lights,omitempty"`
	Livery     string   `json:"livery,omitempty"`
}
