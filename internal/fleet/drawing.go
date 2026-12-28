package fleet

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// How often each AI aircraft's newest sample is written for drawing
// (docs/architecture/traffic.md, "How often: measured"). Once a second is
// enough for the cockpit's smoother; a pushback turns more abruptly and gets
// two. Standing still, five seconds is well inside the fifteen a cockpit waits
// before it drops a target; the report that it has stopped is not held back
// that long (dueIn). Each sample is Lead ahead of the clock, so a
// cockpit always holds the next one.
const (
	drawEvery       = 500 * time.Millisecond
	drawEveryMoving = time.Second
	drawEveryStill  = 5 * time.Second
)

// drawInterval is how often a flight is written for drawing.
func drawInterval(f *motion.Flight) time.Duration {
	s := f.State
	switch {
	case f.Phase == motion.PhasePushback:
		return drawEvery
	case s.OnGround && s.GroundspeedKts == 0 && f.Phase != motion.PhaseTakeoff:
		return drawEveryStill
	default:
		return drawEveryMoving
	}
}

// dueIn is how long after the last write a flight is written again. One that
// has stopped since then is written as soon as a moving one would be: a cockpit
// otherwise carries it on at the speed it last had, and draws it jumping back
// when the stop arrives.
func dueIn(f *motion.Flight, drawnStill bool) time.Duration {
	interval := drawInterval(f)
	if interval == drawEveryStill && !drawnStill {
		return drawEveryMoving
	}
	return interval
}

// identify is how a flown flight is drawn.
func (f *sky) identify(flightID, callsign, icaoType string, modeS uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if flown, found := f.flights[flightID]; found {
		flown.who = traffic.Participant{FlightID: flightID, Callsign: callsign, ICAOType: icaoType, ModeS: modeS,
			Destination: flown.destination}
	}
}

// flying is whether an aircraft of the fleet has this callsign now. An aircraft
// that comes in late and leaves again under the same one is one aircraft, and
// two of a callsign on a frequency cannot be told apart. One resting at its stand
// is on none.
func (f *sky) flying(callsign string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, flown := range f.flights {
		if callsign != "" && !flown.resting && flown.who.Callsign == callsign {
			return true
		}
	}
	return false
}

// draw writes the newest sample, ahead of the clock, of every flight due
// one (drawInterval).
func (f *sky) draw(ctx context.Context) {
	if f.drawn == nil {
		return
	}
	now := time.Now()
	f.mu.Lock()
	var out []traffic.Participant
	for _, flown := range f.flights {
		newest, ok := flown.trajectory.Newest()
		if !ok || flown.unclaimed || flown.who.FlightID == "" {
			continue
		}
		// A tick's slack, so a flight due every drawEvery is not skipped
		// for being a millisecond early.
		if now.Sub(flown.drawnAt) < dueIn(flown.flight, flown.drawnStill)-drawEvery/4 {
			continue
		}
		flown.drawnAt = now
		flown.drawnStill = drawInterval(flown.flight) == drawEveryStill
		p := flown.who
		p.State, p.ObservedAt = drawnState(newest.State), newest.At
		out = append(out, p)
	}
	f.mu.Unlock()
	for _, p := range out {
		_, _ = f.drawn.PutParticipant(ctx, p)
	}
}

// undraw takes a flight out of what the cockpits draw. An aircraft that goes on
// under another flight ID would otherwise be drawn twice at its stand until the last
// state of the first was too old.
func (f *sky) undraw(ctx context.Context, flightID string) error {
	if f.drawn == nil {
		return nil
	}
	return f.drawn.RemoveParticipant(ctx, flightID)
}

// drawnState is a motion state as a cockpit draws it: its attitude and
// configuration and lights as the flight set them (motion/attitude.go,
// motion/lights.go).
func drawnState(s motion.State) traffic.State {
	lights := wire.LightNav
	if s.Beacon {
		lights |= wire.LightBeacon
	}
	if s.Strobe {
		lights |= wire.LightStrobe
	}
	if s.TaxiLight {
		lights |= wire.LightTaxi
	}
	if s.LandingLights {
		lights |= wire.LightLanding
	}
	track := s.HeadingDeg
	if s.Backward {
		// Pushed back: moving the way the tail points.
		track = motion.Wrap360(s.HeadingDeg + 180)
	}
	return traffic.State{LatDeg: s.Position.LatitudeDeg, LonDeg: s.Position.LongitudeDeg, AltFtMSL: s.AltitudeFt,
		HeadingDeg: s.HeadingDeg, TrackDeg: track, PitchDeg: s.PitchDeg, RollDeg: s.RollDeg,
		GroundspeedKts: s.GroundspeedKts, VerticalSpeedFPM: s.VerticalSpeedFPM, OnGround: s.OnGround,
		Gear: s.Gear, Flaps: s.Flaps, Speedbrake: s.Speedbrake, Thrust: s.Thrust, Lights: lights}
}
