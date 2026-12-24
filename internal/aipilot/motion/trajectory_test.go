package motion

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func TestATrajectoryInterpolatesBetweenSamples(t *testing.T) {
	var tr Trajectory
	_, ok := tr.At(t0)
	assert.False(t, ok)
	_, ok = tr.Newest()
	assert.False(t, ok)
	tr.Append(Sample{At: t0, State: State{Position: At(45, -75), AltitudeFt: 1000, HeadingDeg: 350, GroundspeedKts: 200}})
	tr.Append(Sample{At: t0.Add(2 * time.Second), State: State{Position: At(45.002, -75), AltitudeFt: 1200, HeadingDeg: 10, GroundspeedKts: 210, VerticalSpeedFPM: 600}})
	mid, ok := tr.At(t0.Add(time.Second))
	require.True(t, ok)
	assert.InDelta(t, 45.001, mid.Position.LatitudeDeg, 1e-9)
	assert.InDelta(t, 1100, mid.AltitudeFt, 1e-9)
	assert.InDelta(t, 0, Wrap360(mid.HeadingDeg+0.5)-0.5, 1e-9, "350 to 010 through north")
	assert.InDelta(t, 205, mid.GroundspeedKts, 1e-9)
	assert.InDelta(t, 300, mid.VerticalSpeedFPM, 1e-9)
	exact, ok := tr.At(t0)
	require.True(t, ok)
	assert.Equal(t, 1000.0, exact.AltitudeFt)
	_, ok = tr.At(t0.Add(3 * time.Second))
	assert.False(t, ok, "not computed yet")
	_, ok = tr.At(t0.Add(-time.Second))
	assert.False(t, ok)
}

func TestATrajectoryNeverTakesBackTheFuture(t *testing.T) {
	var tr Trajectory
	tr.Append(Sample{At: t0, State: State{AltitudeFt: 1000}})
	tr.Append(Sample{At: t0.Add(2 * time.Second), State: State{AltitudeFt: 2000}})
	tr.Append(Sample{At: t0.Add(time.Second), State: State{AltitudeFt: 9999}})
	tr.Append(Sample{At: t0.Add(2 * time.Second), State: State{AltitudeFt: 9999}})
	assert.Equal(t, 2, tr.Len(), "a sample not after the newest is ignored")
	newest, _ := tr.Newest()
	assert.Equal(t, 2000.0, newest.State.AltitudeFt)
}

func TestATrajectoryKeepsAWindow(t *testing.T) {
	var tr Trajectory
	for i := 0; i <= 40; i++ {
		tr.Append(Sample{At: t0.Add(time.Duration(i) * 250 * time.Millisecond), State: State{AltitudeFt: float64(i)}})
	}
	newest, _ := tr.Newest()
	assert.Equal(t, t0.Add(10*time.Second), newest.At)
	_, ok := tr.At(newest.At.Add(-Keep))
	assert.True(t, ok, "the start of the window still interpolates")
	_, ok = tr.At(newest.At.Add(-Keep - time.Second))
	assert.False(t, ok, "older is gone")
	assert.LessOrEqual(t, tr.Len(), 22)
}
