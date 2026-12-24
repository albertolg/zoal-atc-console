package flightreplay

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// The simulator paused, and the recording kept the clock running.
//
// A pilot who pauses mid-flight leaves a recording where the aeroplane sits
// still for minutes and telemetry arrives a couple of times a minute. Flown
// alone that is harmless. Flown as a convoy it is not: a copy two minutes
// behind is two minutes of clock behind, and across a thirty-five-minute pause
// the original and its copy are parked on the same spot — AC21 into Vancouver
// paused at 15:33 and 15:54, and every copy measured "zero miles apart" there.
//
// So a convoy is flown on flight time: every stretch where an airborne
// aeroplane did not move between two ticks more than pauseGap apart is taken
// out, and everything after it moves earlier by that much.

const (
	// pauseGap is a silence between ticks longer than any the thinning keeps
	// for a moving aeroplane.
	pauseGap = 20 * time.Second
	// pauseMovedNM is how little an aircraft moves across that silence to be
	// paused rather than dropped out of contact.
	pauseMovedNM = 0.05
	// pauseFraction is how small a part of the distance its own groundspeed
	// says it covered an airborne aircraft has to have moved to have been
	// paused. A paused simulator keeps reporting the speed and stops the
	// position, so a frozen stretch shows up even between ticks a few seconds
	// apart, which is how a pause begins and ends.
	pauseFraction = 0.2
	// pauseMinimumNM is the least distance worth judging that way: at a
	// standstill on a short tick there is nothing to compare.
	pauseMinimumNM = 0.1
)

// paused reports a stretch between two ticks the aircraft did not fly.
func paused(before, after Fix) bool {
	if before.OnGround || after.OnGround {
		return false
	}
	gap := after.At.Sub(before.At)
	moved := nauticalMiles(before, after)
	if gap > pauseGap && moved <= pauseMovedNM {
		return true
	}
	expected := before.GroundspeedKts * gap.Hours()
	return expected >= pauseMinimumNM && moved < expected*pauseFraction
}

// Pause is one stretch the simulator was paused.
type Pause struct {
	From, To time.Time
}

// WithoutPauses is this flight on flight time, and the pauses it took out.
func (f *Flight) WithoutPauses() (*Flight, []Pause) {
	track := fixes(f)
	var pauses []Pause
	for i := 1; i < len(track); i++ {
		before, after := track[i-1], track[i]
		if !paused(before, after) {
			continue
		}
		if n := len(pauses); n > 0 && pauses[n-1].To.Equal(before.At) {
			// One pause, reported tick by tick.
			pauses[n-1].To = after.At
			continue
		}
		pauses = append(pauses, Pause{From: before.At, To: after.At})
	}
	if len(pauses) == 0 {
		return f, nil
	}
	// shift is how much earlier a moment moves: every pause wholly before it,
	// and the part of one it falls inside.
	shift := func(at time.Time) time.Time {
		var removed time.Duration
		for _, pause := range pauses {
			switch {
			case !at.After(pause.From):
			case at.After(pause.To):
				removed += pause.To.Sub(pause.From)
			default:
				removed += at.Sub(pause.From)
			}
		}
		return at.Add(-removed)
	}
	moved := func(in []event.Envelope) []event.Envelope {
		out := make([]event.Envelope, len(in))
		for i, envelope := range in {
			envelope.OccurredAt = shift(envelope.OccurredAt)
			out[i] = envelope
		}
		return out
	}
	unpaused := *f
	unpaused.Presence = moved(f.Presence)
	unpaused.Telemetry = moved(f.Telemetry)
	unpaused.Weather = moved(f.Weather)
	unpaused.Transcripts = moved(f.Transcripts)
	unpaused.Deliveries = moved(f.Deliveries)
	unpaused.AsFlown = make([]Said, len(f.AsFlown))
	for i, said := range f.AsFlown {
		said.At = shift(said.At)
		unpaused.AsFlown[i] = said
	}
	return &unpaused, pauses
}
