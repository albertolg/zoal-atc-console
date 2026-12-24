package motion

import (
	"time"
)

// Sample is where an aircraft is at a moment.
type Sample struct {
	At    time.Time
	State State
}

// Trajectory is an aircraft's recent and coming samples, in time order: the
// simulation runs ahead of the clock (docs/architecture/traffic.md, D7), so a
// trajectory holds the seconds already computed and not yet lived. Nothing is
// ever taken back: a sample appended is final.
type Trajectory struct {
	samples []Sample
}

// Keep is how far behind its newest sample a trajectory keeps samples.
const Keep = 5 * time.Second

// Append adds a sample. One not after the newest is ignored: the past is
// final. Samples older than the new one by more than Keep are dropped, but
// the newest sample at or before newest-Keep is kept, so At can still
// interpolate across the start of the window.
func (t *Trajectory) Append(s Sample) {
	if len(t.samples) > 0 && !s.At.After(t.samples[len(t.samples)-1].At) {
		return
	}
	t.samples = append(t.samples, s)
	// Remove samples that are too old
	keepTime := s.At.Add(-Keep)
	for len(t.samples) > 0 && t.samples[0].At.Before(keepTime) {
		t.samples = t.samples[1:]
	}
}

// At is the state at a moment, interpolated linearly between the two samples
// around it: position by latitude and longitude, altitude, groundspeed and
// vertical speed, turn rate, attitude and configuration linearly, the heading the short way round (AngleDiff,
// Wrap360), OnGround taken from the earlier sample. A moment exactly at a
// sample is that sample's state. Before the first sample or after the last:
// false.
func (t *Trajectory) At(at time.Time) (State, bool) {
	if len(t.samples) == 0 {
		return State{}, false
	}
	if at.Before(t.samples[0].At) || at.After(t.samples[len(t.samples)-1].At) {
		return State{}, false
	}

	// Find the two samples that bracket `at`
	var left, right int
	for i := range t.samples {
		if t.samples[i].At.Equal(at) {
			return t.samples[i].State, true
		}
		if t.samples[i].At.After(at) {
			right = i
			break
		}
		left = i
	}

	if left == right {
		// Should not happen due to earlier check, but just in case
		return State{}, false
	}

	// Interpolate between the two samples
	t1 := t.samples[left].At
	t2 := t.samples[right].At
	frac := float64(at.Sub(t1)) / float64(t2.Sub(t1))

	s1 := t.samples[left].State
	s2 := t.samples[right].State

	result := State{
		Position: Point{
			LatitudeDeg:  s1.Position.LatitudeDeg + frac*(s2.Position.LatitudeDeg-s1.Position.LatitudeDeg),
			LongitudeDeg: s1.Position.LongitudeDeg + frac*(s2.Position.LongitudeDeg-s1.Position.LongitudeDeg),
		},
		// The heading turns the short way.
		HeadingDeg:        Wrap360(s1.HeadingDeg + frac*AngleDiff(s1.HeadingDeg, s2.HeadingDeg)),
		AltitudeFt:        s1.AltitudeFt + frac*(s2.AltitudeFt-s1.AltitudeFt),
		GroundspeedKts:    s1.GroundspeedKts + frac*(s2.GroundspeedKts-s1.GroundspeedKts),
		VerticalSpeedFPM:  s1.VerticalSpeedFPM + frac*(s2.VerticalSpeedFPM-s1.VerticalSpeedFPM),
		TurnRateDegPerSec: s1.TurnRateDegPerSec + frac*(s2.TurnRateDegPerSec-s1.TurnRateDegPerSec),
		OnGround:          s1.OnGround,
		Backward:          s1.Backward,
		PitchDeg:          s1.PitchDeg + frac*(s2.PitchDeg-s1.PitchDeg),
		RollDeg:           s1.RollDeg + frac*(s2.RollDeg-s1.RollDeg),
		Gear:              s1.Gear + frac*(s2.Gear-s1.Gear),
		Flaps:             s1.Flaps + frac*(s2.Flaps-s1.Flaps),
		Thrust:            s1.Thrust + frac*(s2.Thrust-s1.Thrust),
		Speedbrake:        s1.Speedbrake + frac*(s2.Speedbrake-s1.Speedbrake),
	}

	return result, true
}

// Newest is the last sample, false when there is none.
func (t *Trajectory) Newest() (Sample, bool) {
	if len(t.samples) == 0 {
		return Sample{}, false
	}
	return t.samples[len(t.samples)-1], true
}

// Len is how many samples it holds.
func (t *Trajectory) Len() int { return len(t.samples) }
