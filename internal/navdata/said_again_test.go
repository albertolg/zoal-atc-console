package navdata_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// springfield is the simulator's data for the taxi at Springfield (KSGF) that goes over 32,
// over 20 and over 32 again.
type springfield struct{}

// overAndBack is that taxi, and the places of it that are hold lines.
var (
	overAndBack = []motion.Point{
		motion.At(37.235883, -93.387066), // n101
		motion.At(37.237629, -93.384305), // n100
		motion.At(37.238025, -93.38368),  // n99
		motion.At(37.238311, -93.383249), // n124
		motion.At(37.238536, -93.382899), // n125
		motion.At(37.238791, -93.382493), // n126
		motion.At(37.23908, -93.382408),  // n127
		motion.At(37.240107, -93.383404), // n130
		motion.At(37.240729, -93.384031), // n129
		motion.At(37.241193, -93.384486), // n128
		motion.At(37.24153, -93.384823),  // n227
		motion.At(37.241801, -93.385088), // n131
		motion.At(37.242048, -93.385335), // n132
		motion.At(37.24222, -93.385504),  // n133
		motion.At(37.242529, -93.385808), // n205
		motion.At(37.242695, -93.385979), // n134
		motion.At(37.242966, -93.386235), // n135
		motion.At(37.243201, -93.386459), // n136
		motion.At(37.243297, -93.386771), // n109
		motion.At(37.243124, -93.387091), // n216
		motion.At(37.242962, -93.387225), // n215
		motion.At(37.242664, -93.387449), // n39
		motion.At(37.242283, -93.387744), // n213
		motion.At(37.242089, -93.387894), // n37
		motion.At(37.241594, -93.388276), // n212
		motion.At(37.241322, -93.388479), // n41
		motion.At(37.241069, -93.388672), // n211
		motion.At(37.240767, -93.388966), // n87
		motion.At(37.24072, -93.389438),  // n86
	}
	springfieldLines = map[int]string{1: "32", 4: "32", 11: "2", 17: "2", 20: "32", 24: "32"}
)

func (*springfield) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	surface := contract.Surface{AirportID: "KSGF", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "14", LatitudeDeg: 37.2552708, LongitudeDeg: -93.4005212},
			{Ident: "32", LatitudeDeg: 37.2379929, LongitudeDeg: -93.3835238},
		}},
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "2", LatitudeDeg: 37.2356699, LongitudeDeg: -93.3892307},
			{Ident: "20", LatitudeDeg: 37.2535213, LongitudeDeg: -93.3803052},
		}},
	}}
	for i, at := range overAndBack {
		node := contract.SurfaceNode{Kind: contract.SurfaceTaxiway, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
		if runway := springfieldLines[i]; runway != "" {
			node.Kind, node.Runway = contract.SurfaceRunwayHold, runway
		}
		surface.Nodes = append(surface.Nodes, node)
	}
	return &navdata.Airport{ICAO: "KSGF", Surface: surface}, icao == "KSGF", nil
}

func (*springfield) Fix(context.Context, string, float64, float64) (navdata.Fix, bool, error) {
	return navdata.Fix{}, false, nil
}

func (*springfield) Variation(context.Context, float64, float64) (float64, bool, error) {
	return 0, false, nil
}

// SKW5250 was over 32 when Ground said the rest of the taxi: the whole route again, "hold
// short of 20, hold short of 32". It took the 32 for the crossing behind it. Cleared over 20 it
// stood for the last hour of the flight, thirteen clearances. Before it knew which runway a
// line is of (#1725) it taxied over 32 the second time with no clearance.
func TestARouteSaidAgainHoldsShortOfTheRunwayStillToCome(t *testing.T) {
	places := navdata.NewPlaces(&springfield{})
	for name, saidAt := range map[string]int{"never": 0, "on the runway": 2, "across it": 6, "at the next line": 10} {
		t.Run(name, func(t *testing.T) {
			f := motion.Parked(overAndBack[0], 51, 1268, motion.PerformanceOf("CRJ7"))
			told := func(element contract.Element) { f.Obey([]contract.Element{element}, "KSGF", places) }
			taxi := func(runways ...string) contract.Element {
				return contract.Element{Kind: contract.ElementTaxi, Fix: "Gate 1", Route: overAndBack, HoldShort: runways}
			}
			metresTo := func(point int) float64 {
				return motion.DistanceNM(f.State.Position, overAndBack[point]) * motion.MetresPerNM
			}
			stopsAt := func(point int) {
				t.Helper()
				for range 400 {
					f.Advance(1)
					if f.State.GroundspeedKts == 0 {
						break
					}
				}
				require.Less(t, metresTo(point), 25.0, "stops at the line of %s", springfieldLines[point])
			}

			told(taxi("32", "20", "32"))
			stopsAt(1)
			told(contract.OnRunway(contract.ElementCrossRunway, "32"))
			if saidAt > 0 {
				for i := 0; i < 400 && metresTo(saidAt) > 20; i++ {
					f.Advance(1)
				}
				told(taxi("20", "32"))
			}
			stopsAt(11)
			told(contract.OnRunway(contract.ElementCrossRunway, "20"))
			stopsAt(20)
			told(contract.OnRunway(contract.ElementCrossRunway, "32"))
			stopsAt(len(overAndBack) - 1)
			assert.Equal(t, motion.PhaseStopped, f.Phase)
		})
	}
}

// Told to hold position on 32, with only the later crossing of it left to hold short of, it
// still goes on off it.
func TestARouteSaidAgainOnTheRunwayDoesNotStopItThere(t *testing.T) {
	places := navdata.NewPlaces(&springfield{})
	f := motion.Parked(overAndBack[2], 51, 1268, motion.PerformanceOf("CRJ7"))
	f.State.GroundspeedKts = 15
	f.Obey([]contract.Element{{Kind: contract.ElementTaxi, Fix: "Gate 1", Route: overAndBack, HoldShort: []string{"20", "32"}}}, "KSGF", places)
	f.Advance(1)
	f.Obey([]contract.Element{contract.Actionless(contract.ElementHoldPosition)}, "KSGF", places)
	for range 100 {
		f.Advance(1)
	}
	threshold, end := motion.At(37.2379929, -93.3835238), motion.At(37.2552708, -93.4005212)
	assert.Zero(t, f.State.GroundspeedKts)
	assert.Greater(t, math.Abs(motion.CrossTrackNM(threshold, end, f.State.Position))*motion.MetresPerNM, 59.0)
}
