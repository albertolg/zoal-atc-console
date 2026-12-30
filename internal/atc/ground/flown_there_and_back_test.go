package ground_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// ohareData is the simulator's data for that part of O'Hare.
type ohareData struct{}

func (*ohareData) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	return &navdata.Airport{ICAO: "KORD", Surface: ohareThereAndBack()}, icao == "KORD", nil
}

func (*ohareData) Fix(context.Context, string, float64, float64) (navdata.Fix, bool, error) {
	return navdata.Fix{}, false, nil
}

func (*ohareData) Variation(context.Context, float64, float64) (float64, bool, error) {
	return 0, false, nil
}

// untilStopped flies the aircraft until it stands at a hold line or its stand, and
// is the place of the diagram nearest it.
func untilStopped(t *testing.T, f *motion.Flight) string {
	t.Helper()
	for range 900 {
		f.Advance(1)
		if f.State.GroundspeedKts == 0 && (f.Holding() || f.Phase == motion.PhaseStopped) {
			break
		}
	}
	require.Zero(t, f.State.GroundspeedKts)
	nearest := slices.MinFunc(ohareThereAndBack().Nodes, func(a, b contract.SurfaceNode) int {
		if metresTo(f, a) < metresTo(f, b) {
			return -1
		}
		return 1
	})
	require.Less(t, metresTo(f, nearest), 25.0)
	return nearest.ID
}

func metresTo(f *motion.Flight, node contract.SurfaceNode) float64 {
	// Its nose gear is what stops at a line.
	return motion.DistanceNM(motion.NoseGear(f.State, f.Perf), motion.At(node.LatitudeDeg, node.LongitudeDeg)) * motion.MetresPerNM
}

// worldOf is the aircraft as Ground is shown it.
func worldOf(f *motion.Flight) contract.WorldView {
	world := standingAt(f.State.Position.LatitudeDeg, f.State.Position.LongitudeDeg)
	world.Ownship.HeadingDeg, world.Ownship.GroundspeedKts = f.State.HeadingDeg, f.State.GroundspeedKts
	return world
}

// RPA3690's taxi, flown by the simulated pilot with what Ground gives it: it stops
// at both lines of 27L and at 27C's, stays until it is cleared over each, and gets
// to its stand. It does so whether Ground gets to say the rest of the way after a
// crossing or has no time to.
func TestTheSimulatedPilotStopsAtEveryLineGroundHoldsItAt(t *testing.T) {
	for name, toldTheRest := range map[string]bool{"nothing said between crossings": false, "told the rest after each": true} {
		t.Run(name, func(t *testing.T) {
			h, taxi := sentThereAndBack(t)
			places := navdata.NewPlaces(&ohareData{})
			f := motion.Parked(motion.At(41.986791, -87.924086), 180, 666, motion.PerformanceOf("E75L"))
			told := func(element contract.Element) { f.Obey([]contract.Element{element}, "KORD", places) }
			told(*taxi.Taxi)
			readItBack(t, h)

			for _, hold := range []struct{ runway, line, other string }{
				{"27L", "n412", "27C"}, {"27L", "n556", "27C"}, {"27C", "n420", "27L"},
			} {
				require.Equal(t, hold.line, untilStopped(t, f))
				require.Equal(t, hold.runway, report(t, h.Tune(groundChannel), worldOf(f)), "offered to Tower where it stopped")
				told(contract.OnRunway(contract.ElementCrossRunway, hold.other))
				require.Equal(t, hold.line, untilStopped(t, f), "not cleared over this one")

				told(contract.OnRunway(contract.ElementCrossRunway, hold.runway))
				f.Advance(5)
				told(contract.OnRunway(contract.ElementCrossRunway, hold.runway))
				for range 25 {
					f.Advance(1)
				}
				takenAcross(t, h, hold.runway, worldOf(f))
				if toldTheRest {
					rest := groundState(t, h).Taxi.Taxi
					require.NotNil(t, rest)
					told(*rest)
				}
			}
			assert.Equal(t, "s323", untilStopped(t, f))
		})
	}
}
