package gateway

import "time"

// simClock maps the simulator's own clock onto this console's, for one
// connection (#1129).
//
// A telemetry frame is stamped when the gateway reads it, and that stamp
// carries the network's jitter: on the ground about ±60 ms, with frames
// arriving in bursts that share one stamp a few metres apart, and stalls of
// seconds. Every cockpit drawing the pilot interpolates on that stamp, so it
// drew each burst as a jump: 1,084 m/s² of acceleration at the 99th
// percentile on the ground, against 24 m/s² for the same reports on the
// simulator's clock (docs/architecture/traffic.md, "How often: measured").
//
// The simulator's clock (now_secs) says when each frame was true, but it is
// not the wall's. Over a recorded flight it drifted 18 s, at up to 7 ms a
// second either way, and it stops while the simulator is paused. So the
// offset from it to this console's clock is estimated, as the smallest
// arrival-minus-sample offset over the last simClockWindow. That is the true
// offset plus the least network delay seen, which is the most anybody can
// know. The offset applied moves toward that minimum at no more than
// simClockSlew: a minimum that steps would step every stamp after it, which a
// cockpit draws as a jump in speed.
//
// The estimate starts again where the simulator's clock is no longer the
// same timeline: it runs backwards (a reload), or it falls more than
// simClockRestart behind the wall between two frames (a pause); and when
// frames stop arriving for longer than the window, which leaves nothing to
// estimate from. A frame a second in cruise is not a silence.
//
// It is held per connection, because the gateway holding the socket is the
// one place that sees every one of a flight's frames, in order.
type simClock struct {
	window   []simOffset // arrivals in order, offsets increasing: a monotone deque
	used     float64     // the offset applied, seconds
	lastSim  float64
	lastSeen time.Time
	started  bool
}

type simOffset struct {
	arrived time.Time
	offset  float64 // arrival, in Unix seconds, minus the simulator's time
}

const (
	simClockWindow  = 10 * time.Second
	simClockSlew    = 0.01 // seconds of offset per second of simulator time
	simClockRestart = 1.0  // seconds the simulator's clock may fall behind the wall between frames
)

// stamp is when a frame the simulator dated sim seconds, read at arrived,
// was true, on this console's clock. A frame with no simulator time (zero
// or negative) is stamped with its arrival.
func (c *simClock) stamp(sim float64, arrived time.Time) time.Time {
	if !(sim > 0) {
		c.started = false
		return arrived
	}
	offset := float64(arrived.UnixNano())/1e9 - sim

	if c.started {
		simStep, wallStep := sim-c.lastSim, arrived.Sub(c.lastSeen).Seconds()
		if simStep < 0 || wallStep > simClockWindow.Seconds() || wallStep-simStep > simClockRestart {
			c.started = false
		}
	}
	if !c.started {
		c.window, c.used, c.lastSim, c.started = c.window[:0], offset, sim, true
	}

	for len(c.window) > 0 && c.window[len(c.window)-1].offset >= offset {
		c.window = c.window[:len(c.window)-1]
	}
	c.window = append(c.window, simOffset{arrived: arrived, offset: offset})
	for c.window[0].arrived.Before(arrived.Add(-simClockWindow)) {
		c.window = c.window[1:]
	}

	step := simClockSlew * (sim - c.lastSim)
	c.used += min(max(c.window[0].offset-c.used, -step), step)
	c.lastSim, c.lastSeen = sim, arrived
	at := sim + c.used
	return time.Unix(0, int64(at*1e9)).In(arrived.Location())
}
