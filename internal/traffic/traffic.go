// Package traffic is what a cockpit that draws traffic is sent: the other
// pilots, relayed as they report, and the AI aircraft the console flies,
// ahead of the clock (docs/architecture/traffic.md, "Drawing").
//
// Nothing here decides ATC or flies anything: the publisher only says where
// everybody is.
package traffic

import "github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"

// State is everything a client needs to draw an aircraft. Units are in the
// field names; angles are degrees true, 0..360.
type State struct {
	LatDeg           float64 `json:"lat_deg"`
	LonDeg           float64 `json:"lon_deg"`
	AltFtMSL         float64 `json:"alt_ft_msl"`
	HeadingDeg       float64 `json:"heading_deg"`
	TrackDeg         float64 `json:"track_deg"`
	PitchDeg         float64 `json:"pitch_deg"`
	RollDeg          float64 `json:"roll_deg"`
	GroundspeedKts   float64 `json:"groundspeed_kts"`
	VerticalSpeedFPM float64 `json:"vertical_speed_fpm"`
	OnGround         bool    `json:"on_ground"`
	Gear             float64 `json:"gear"`       // 0 up .. 1 down
	Flaps            float64 `json:"flaps"`      // 0 .. 1
	Speedbrake       float64 `json:"speedbrake"` // 0 .. 1
	Thrust           float64 `json:"thrust"`     // 0 .. 1
	Lights           uint32  `json:"lights"`     // wire.Light* bits
}

func (s *State) position() motion.Point { return motion.At(s.LatDeg, s.LonDeg) }
