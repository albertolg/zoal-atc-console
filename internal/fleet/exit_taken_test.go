package fleet

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// twoExits is a field whose runway has an exit 600 metres on and one 400 after it.
type twoExits struct{ nowhere }

func (*twoExits) Exit(_, _ string, at motion.Point, headingDeg float64, _ motion.Size) []motion.Point {
	for _, along := range []float64{600, 1000} {
		node := motion.Destination(worldWest, 90, along/motion.MetresPerNM)
		if motion.AlongTrackNM(at, motion.Destination(at, headingDeg, 1), node)*motion.MetresPerNM >= 30 {
			return []motion.Point{node, motion.Destination(node, 180, 150/motion.MetresPerNM)}
		}
	}
	return nil
}

// An aircraft rolling out sees who stands in the exits well ahead of it, not only
// those a taxi would stop behind.
func TestARolloutSeesWhoStandsInTheExitAhead(t *testing.T) {
	rolling := flownParked(worldWest)
	rolling.Phase, rolling.State.HeadingDeg, rolling.State.GroundspeedKts = motion.PhaseRollout, 90, 80
	snapshot := rolling.Snapshot()
	snapshot.ExitRunway = "09"
	snapshot.Runway = motion.Runway{Ident: "09", Threshold: worldWest, CourseDeg: 90, LengthM: 2000}
	arrival, err := motion.Restore(snapshot, &twoExits{})
	require.NoError(t, err)

	f := newSky(&nowhere{}, nil)
	f.add("ai:arrival", arrival, "WEST", "EAST", nil, wire.TelemetrySnapshot{})
	first := motion.Destination(worldWest, 90, 600/motion.MetresPerNM)
	standing := flownParked(motion.Destination(first, 180, 140/motion.MetresPerNM))
	standing.Phase = motion.PhaseStopped
	f.add("ai:standing", standing, "WEST", "EAST", nil, wire.TelemetrySnapshot{})
	for range 4 * 120 {
		if arrival.Phase == motion.PhaseTaxiing {
			break
		}
		f.keepDistance()
		arrival.Advance(0.25)
	}
	require.Equal(t, motion.PhaseTaxiing, arrival.Phase)
	assert.InDelta(t, 1000, motion.DistanceNM(worldWest, arrival.State.Position)*motion.MetresPerNM, 60, "the second exit")
}
