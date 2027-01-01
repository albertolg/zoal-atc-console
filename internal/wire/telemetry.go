package wire

// TrafficStatus distinguishes an absent surveillance feed from an empty sky.
// Only the client can tell them apart, and the console must never merge the
// two: "unavailable" means the TCAS datarefs did not resolve, "known_empty"
// means they did and no aircraft is there.
const (
	TrafficUnavailable = "unavailable"
	TrafficKnownEmpty  = "known_empty"
	TrafficCurrent     = "current"
)

// Telemetry is the aircraft's position report. Every field is always present:
// the client omits nothing, and absent data arrives as zero rather than null.
//
// The cadence is the client's own, and phase-aware: 5Hz on the surface, 2Hz
// below 5000ft AGL, 1Hz enroute. On the surface the console asks for less (see
// TelemetryControl in outbound.go).
type Telemetry struct {
	Type      string             `json:"type"`
	SessionID string             `json:"session_id"`
	State     *TelemetrySnapshot `json:"telemetry"`
}

func (*Telemetry) FrameType() string { return TypeTelemetry }

// TelemetrySnapshot is the nested body of a Telemetry frame, in wire order.
type TelemetrySnapshot struct {
	LatitudeDeg   float64 `json:"latitude_deg"`
	LongitudeDeg  float64 `json:"longitude_deg"`
	AltitudeFtMSL float64 `json:"altitude_ft_msl"`
	// PressureAltitudeFt is what a Mode C transponder reports: the altimeter
	// set to 29.92. Additive, so a plugin that predates it sends nothing and
	// the field stays nil rather than reading as sea level.
	PressureAltitudeFt   *float64 `json:"pressure_altitude_ft,omitempty"`
	HeightAGLFt          float64  `json:"height_agl_ft"`
	GroundspeedKts       float64  `json:"groundspeed_kts"`
	IndicatedAirspeedKts float64  `json:"indicated_airspeed_kts"`
	VerticalSpeedFPM     float64  `json:"vertical_speed_fpm"`
	HeadingTrueDeg       float64  `json:"heading_true_deg"`
	OnGround             bool     `json:"on_ground"`

	// Authoritative ownship identity. Older plugins omit these additive fields,
	// which decodes safely as unknown; the console must never fill them from a
	// nearby traffic observation.
	Callsign string `json:"callsign"`
	ICAOType string `json:"icao_type"`
	ModeS    int    `json:"mode_s"`

	COM1FreqMHz    float64 `json:"com1_freq_mhz"`
	COM2FreqMHz    float64 `json:"com2_freq_mhz"`
	COM1StandbyMHz float64 `json:"com1_standby_mhz"`
	COM2StandbyMHz float64 `json:"com2_standby_mhz"`
	// ActiveCOM is 1 or 2, or 0 when the sim did not say.
	ActiveCOM int `json:"active_com"`

	AirportID   string `json:"airport_id"`
	AirportName string `json:"airport_name"`

	// Own-ship interpolated weather, not the METAR. WeatherMETAR is the
	// authoritative observation; these are what the aircraft is flying through.
	WindDirectionDeg float64 `json:"wind_direction_deg"`
	WindSpeedKt      float64 `json:"wind_speed_kt"`
	VisibilityM      float64 `json:"visibility_m"`
	CloudType        int     `json:"cloud_type"`
	CloudBaseFtMSL   float64 `json:"cloud_base_ft_msl"`
	TemperatureC     float64 `json:"temperature_c"`
	DewpointC        float64 `json:"dewpoint_c"`
	QNHInHg          float64 `json:"qnh_inhg"`
	QNHHPa           float64 `json:"qnh_hpa"`

	// TransponderCode is a decimal integer, so a squawk of 0100 arrives as 100.
	TransponderCode int `json:"transponder_code"`
	TransponderMode int `json:"transponder_mode"`

	// What the instruments are set to, as Mode S Enhanced Surveillance
	// downlinks it. Additive: a plugin that predates them sends nothing and
	// each stays nil rather than reading as zero.
	SelectedAltitudeFt *float64 `json:"selected_altitude_ft,omitempty"`
	BaroSettingInHg    *float64 `json:"baro_setting_inhg,omitempty"`
	SelectedHeadingDeg *float64 `json:"selected_heading_deg,omitempty"`

	TrafficStatus    string `json:"traffic_status"`
	TrafficTruncated bool   `json:"traffic_truncated"`
	// The census: what the sim had, against what this frame carries, so that
	// targets dropped by a bound can be told from a failed feed.
	TrafficReported        int             `json:"traffic_reported"`
	TrafficSeen            int             `json:"traffic_seen"`
	TrafficDroppedRange    int             `json:"traffic_dropped_range"`
	TrafficDroppedVertical int             `json:"traffic_dropped_vertical"`
	TrafficDroppedCap      int             `json:"traffic_dropped_cap"`
	Traffic                []TrafficTarget `json:"traffic"`

	// Render is what a traffic_v1 client adds so other pilots can draw it
	// (traffic.go). Embedded, so its keys sit flat in this body as the client
	// writes them.
	Render

	Paused bool `json:"paused"`
	// NowSecs is the sim's monotonic clock, not a Unix epoch. It stops while
	// the sim is paused, so it dates frames against each other and nothing else.
	NowSecs float64 `json:"now_secs"`
}

// TrafficTarget is one aircraft in the surveillance picture. Nothing derived is
// on the wire: range, bearing, closure and wake category are the console's
// work.
type TrafficTarget struct {
	// ID is the Mode S address as a decimal integer, and is 0 when the sim
	// publishes none. It is not a stable key.
	ID               int     `json:"id"`
	Callsign         string  `json:"callsign"`
	ICAOType         string  `json:"icao_type"`
	LatDeg           float64 `json:"lat_deg"`
	LonDeg           float64 `json:"lon_deg"`
	AltFtMSL         float64 `json:"alt_ft_msl"`
	GroundspeedKts   float64 `json:"groundspeed_kts"`
	VerticalSpeedFPM float64 `json:"vertical_speed_fpm"`
	TrackDeg         float64 `json:"track_deg"`
	HeadingDeg       float64 `json:"heading_deg"`
	// OnGround comes from weight-on-wheels, not inferred from altitude.
	OnGround bool `json:"on_ground"`
}
