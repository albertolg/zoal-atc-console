// Package motion is how an aircraft the console flies itself moves: its
// dynamics, the procedure legs it flies, the taxi route it follows and the
// approach it lands on (docs/architecture/traffic.md, "Time" and T5).
//
// It decides nothing about ATC. What an aircraft is told comes in as
// autopilot targets and steerer; motion turns them into where the aircraft
// is a moment later. Everything here is pure: no clock, no I/O, no randomness,
// so the same inputs fly the same path, which is what lets the console compute
// an aircraft's next seconds ahead and never take them back.
package motion

import "github.com/x-z7a/zoal-atc-console/internal/geo"

// Point is a place on the earth.
type Point = geo.Point

// At is the point at a latitude and longitude.
func At(latitudeDeg, longitudeDeg float64) Point { return geo.At(latitudeDeg, longitudeDeg) }

// State is where an aircraft is and how it is moving. There is no wind, so
// the track over the ground is the heading, and the groundspeed is the speed.
type State struct {
	Position Point
	// AltitudeFt is above mean sea level.
	AltitudeFt float64
	// HeadingDeg is true, [0, 360).
	HeadingDeg       float64
	GroundspeedKts   float64
	VerticalSpeedFPM float64
	// TurnRateDegPerSec is how fast the heading is changing, right positive:
	// a turn rolls in and out rather than starting at full rate.
	TurnRateDegPerSec float64 `json:",omitempty"`
	OnGround          bool
	// Backward is an aircraft moving tail first, pushed back: its track is
	// the reverse of its heading.
	Backward bool

	// How it looks (attitude.go): degrees nose up and right wing down, and
	// gear, flaps, thrust and spoilers from 0 to 1.
	PitchDeg   float64 `json:",omitempty"`
	RollDeg    float64 `json:",omitempty"`
	Gear       float64 `json:",omitempty"`
	Flaps      float64 `json:",omitempty"`
	Thrust     float64 `json:",omitempty"`
	Speedbrake float64 `json:",omitempty"`

	// The exterior lights it has on (lights.go); navigation lights always.
	Beacon        bool `json:",omitempty"`
	Strobe        bool `json:",omitempty"`
	TaxiLight     bool `json:",omitempty"`
	LandingLights bool `json:",omitempty"`
}

// Targets is what the autopilot holds. A target with its Has flag false is
// left alone: the aircraft keeps what it is doing.
type Targets struct {
	TrackDeg    float64
	HasTrack    bool
	AltitudeFt  float64
	HasAltitude bool
	SpeedKts    float64
	HasSpeed    bool
	// DecelKtsPerSec, where non-zero, is how fast the speed comes off toward
	// SpeedKts in place of the air or ground constant: a rollout brakes
	// harder than the air slows and more gently than a taxi stops.
	DecelKtsPerSec float64
	// VerticalSpeedFPM, where non-zero, is the rate flown toward AltitudeFt
	// instead of the performance's climb or descent: a glide path.
	VerticalSpeedFPM float64
	// ArriveFPM is the vertical speed to arrive at AltitudeFt with: 0 levels
	// off there, and a final's touchdown rate is its flare.
	ArriveFPM float64
	// ArriveAccelFPMPerSec, where non-zero, is how gently the capture onto
	// AltitudeFt takes the vertical speed off, in place of
	// VerticalAccelFPMPerSec: a flare is gentler, and so longer, than a
	// level-off. It shapes the capture only; anything else the vertical speed
	// does still moves at VerticalAccelFPMPerSec.
	ArriveAccelFPMPerSec float64
}

// Steer is what a steerer asks for now.
type Steer struct {
	// TrackDeg is the true track to fly.
	TrackDeg float64
	// SpeedKts is the speed the steerer wants; zero is no opinion, unless
	// Stop is set.
	SpeedKts float64
	// Stop asks the aircraft to stop where it is: a hold short.
	Stop bool
	// Done is the steerer finished: the next one takes over.
	Done bool
}

// Steerer is something an aircraft follows: a procedure leg, a taxi route, a
// final approach. It may keep state between calls (a hold's position in its
// racetrack); call it once per step, in order.
type Steerer interface {
	Steer(s State) Steer
}

// Steering is the targets a steerer's steer asks for, over the ones given.
func Steering(base Targets, steer Steer) Targets {
	base.TrackDeg, base.HasTrack = steer.TrackDeg, true
	switch {
	case steer.Stop:
		base.SpeedKts, base.HasSpeed = 0, true
	case steer.SpeedKts > 0:
		base.SpeedKts, base.HasSpeed = steer.SpeedKts, true
	}
	return base
}
