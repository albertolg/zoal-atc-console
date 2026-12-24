package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

func taxiTo(f *Flight, stand string, runway string, to Point) {
	f.Obey([]contract.Element{{Kind: contract.ElementTaxi, Fix: stand, Runway: runway,
		Route: []geo.Point{f.State.Position, to}}}, "CYOW", &field{})
}

func taxiUntilStopped(t *testing.T, f *Flight) {
	t.Helper()
	for range 2000 {
		f.Advance(0.5)
		if f.Phase == PhaseStopped {
			return
		}
	}
	require.Equal(t, PhaseStopped, f.Phase, "never finished its taxi")
}

// A landed flight that has taxied in to a stand has arrived; one stopped
// anywhere else, or one about to taxi out, has not.
func TestALandedFlightArrivesAtItsStand(t *testing.T) {
	start := At(45.32, -75.66)
	f := Parked(start, 90, 374, Performance{ExitKts: 20})
	f.now.Landed = true
	assert.False(t, f.Arrived(), "on a stand it never taxied to: where it starts its day")

	taxiTo(f, "", "25", Destination(start, 90, 0.1))
	taxiUntilStopped(t, f)
	assert.False(t, f.Arrived(), "at a runway's hold short")

	gate := Destination(f.State.Position, 90, 0.1)
	taxiTo(f, "Gate 28", "", gate)
	assert.False(t, f.Arrived(), "still taxiing")
	taxiUntilStopped(t, f)
	assert.True(t, f.Arrived(), "in at its gate")

	restored, err := Restore(f.Snapshot(), &field{})
	require.NoError(t, err)
	assert.True(t, restored.Arrived(), "a console that flies it on knows it too")

	f.Pushback([]Point{gate, Destination(gate, 270, 0.02)}, 0)
	assert.False(t, f.Arrived(), "pushed back")

	g := Parked(start, 90, 374, Performance{ExitKts: 20})
	taxiTo(g, "Gate 28", "", Destination(start, 90, 0.1))
	taxiUntilStopped(t, g)
	assert.False(t, g.Arrived(), "a stand to stand reposition is not the end of a flight that never flew")
}
