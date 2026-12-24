package gateway

import (
	"math/rand"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

var simEpoch = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

// The live finding (#1129): frames are read with jitter and in bursts, and a
// cockpit interpolating on the arrival drew each burst as a jump. Stamped on
// the simulator's clock, five-a-second frames are five a second apart again,
// whatever the network did to them.
func TestJitteredFramesAreStampedWhenTheyWereTrue(t *testing.T) {
	var c simClock
	rng := rand.New(rand.NewSource(1))
	const latency = 80 * time.Millisecond
	var stamps []time.Time
	for i := range 600 {
		sim := 100 + float64(i)*0.2
		jitter := time.Duration(rng.Intn(120)) * time.Millisecond
		if i%25 == 10 {
			jitter = 400 * time.Millisecond // a stall, and the burst behind it
		}
		arrived := simEpoch.Add(time.Duration(sim*float64(time.Second)) + latency + jitter)
		stamps = append(stamps, c.stamp(sim, arrived))
	}
	// Within the slew: as the least delay in the window changes, the offset
	// moves at most simClockSlew, 2 ms on a 200 ms gap. Arrival stamps were
	// off by the whole jitter, up to 400 ms here.
	for i := 100; i < len(stamps); i++ {
		gap := stamps[i].Sub(stamps[i-1])
		assert.InDelta(t, 200, gap.Seconds()*1000, 200*simClockSlew+0.01, "frame %d: %v after the last", i, gap)
	}
	// Stamped at the simulator's time plus the least delay seen, never later
	// than the frame arrived.
	assert.InDelta(t, 0, stamps[599].Sub(simEpoch.Add(time.Duration((100+599*0.2)*float64(time.Second))+latency)).Seconds(), 0.002)
}

// The simulator's clock is not the wall's: one recorded flight drifted 7 ms
// a second. The mapping follows without stepping.
func TestADriftingSimulatorClockIsFollowedSmoothly(t *testing.T) {
	var c simClock
	const drift = 0.007 // wall seconds gained per simulator second
	var prev time.Time
	for i := range 5000 {
		sim := 50 + float64(i)*0.2
		arrived := simEpoch.Add(time.Duration((sim*(1+drift))*float64(time.Second)) + 50*time.Millisecond)
		stamp := c.stamp(sim, arrived)
		if i > 0 {
			gap := stamp.Sub(prev).Seconds()
			assert.InDelta(t, 0.2*(1+drift), gap, 0.2*0.011, "frame %d: the stamps stepped", i)
		}
		prev = stamp
		assert.False(t, stamp.After(arrived.Add(time.Millisecond)), "frame %d stamped after it arrived", i)
	}
	// A rising offset's least value in the window is its oldest, so the
	// stamps run up to drift*window early: a constant shift, 70 ms here,
	// which the 1.5 s a cockpit draws a pilot behind absorbs.
	behind := simEpoch.Add(time.Duration((50+4999*0.2)*(1+drift)*float64(time.Second)) + 50*time.Millisecond).Sub(prev)
	assert.InDelta(t, drift*simClockWindow.Seconds(), behind.Seconds(), 0.005, "kept up with the drift")
}

// A pause stops the simulator's clock and a reload starts it again; either
// way the old offset is no longer this timeline's, and it is taken afresh
// rather than slewed toward for minutes.
func TestAPauseOrAReloadStartsTheMappingAgain(t *testing.T) {
	var c simClock
	at := func(sim, wall float64) time.Time {
		return c.stamp(sim, simEpoch.Add(time.Duration(wall*float64(time.Second))))
	}
	for i := range 50 {
		at(10+float64(i)*0.2, 10.05+float64(i)*0.2)
	}
	// Paused for a minute: the simulator's clock held at 19.8.
	after := at(20.0, 80.05)
	assert.InDelta(t, 80.05, after.Sub(simEpoch).Seconds(), 1e-6, "after a pause, stamped on the new offset at once")
	assert.InDelta(t, 80.25, at(20.2, 80.25).Sub(simEpoch).Seconds(), 1e-6)

	// Reloaded: the simulator's clock starts again near zero.
	assert.InDelta(t, 81.0, at(0.5, 81.0).Sub(simEpoch).Seconds(), 1e-6, "a reload is a new timeline")
	// No simulator time at all: the arrival.
	assert.Equal(t, simEpoch.Add(90*time.Second), c.stamp(0, simEpoch.Add(90*time.Second)))
}
