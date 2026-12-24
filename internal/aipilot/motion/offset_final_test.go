package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var (
	dca19 = Runway{Ident: "19", Threshold: At(38.8567472, -77.0387250),
		CourseDeg: BearingDeg(At(38.8567472, -77.0387250), At(38.8415833, -77.0367472)), ElevationFt: 12}
	daric, suney = At(38.965013889, -77.153188889), At(38.933802778, -77.118522222)
	rorrk, slakr = At(38.909847222, -77.098894444), At(38.900558333, -77.067630556)
	dalla, udere = At(38.891708333, -77.057527778), At(38.876577778, -77.040272222)
	rnavY19      = []Leg{{Path: "IF", Fix: daric, HasFix: true}, {Path: "TF", Fix: suney, HasFix: true},
		{Path: "TF", Fix: rorrk, HasFix: true}, {Path: "TF", Fix: slakr, HasFix: true}, {Path: "TF", Fix: dalla, HasFix: true},
		{Path: "TF", Fix: udere, HasFix: true}, {Path: "TF", Fix: dca19.Threshold, HasFix: true}}
)

// washington is Washington National as Places, its RNAV Y to 19 published.
type washington struct{ field }

func (*washington) Runway(string, string) (Runway, bool) { return dca19, true }
func (*washington) Procedure(_, name, _ string) ([]Leg, bool) {
	return rnavY19, name == "R19-Y"
}
func (*washington) Variation(Point) float64 { return -11 }

// Cleared for the RNAV Y to 19 the aircraft comes down the river by its
// published fixes, rather than down a runway centreline forty degrees off
// them, and lands on the runway (Approach A86).
func TestAnOffsetFinalIsFlownByItsFixes(t *testing.T) {
	start := Destination(daric, BearingDeg(suney, daric), 5)
	f := Airborne(State{Position: start, AltitudeFt: 2700, HeadingDeg: 139, GroundspeedKts: 180}, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "R19-Y", Runway: "19"},
		{Kind: contract.ElementClearedLand, Runway: "19"}}, "KDCA", &washington{})
	closest := map[Point]float64{daric: 99, suney: 99, slakr: 99, udere: 99}
	for range 900 {
		// Kept as it is flown, so a console adopting it mid-approach flies it on.
		restored, err := Restore(f.Snapshot(), &washington{})
		require.NoError(t, err)
		f = restored
		f.Advance(1)
		for fix := range closest {
			closest[fix] = min(closest[fix], DistanceNM(f.State.Position, fix))
		}
		if f.State.OnGround {
			break
		}
	}
	require.True(t, f.State.OnGround, "it landed")
	for fix, miles := range closest {
		assert.Less(t, miles, 0.4, "passed %v", fix)
	}
	assert.Less(t, DistanceNM(f.State.Position, dca19.Threshold), 0.6)
	assert.InDelta(t, 0, CrossTrackNM(dca19.Threshold, Destination(dca19.Threshold, dca19.CourseDeg, 1), f.State.Position)*MetresPerNM, 30)
}

func TestAFinalDownTheRunwayNeedsNoFixes(t *testing.T) {
	on := func(nm float64) Leg {
		return Leg{Path: "TF", Fix: Destination(dca19.Threshold, dca19.CourseDeg+180, nm), HasFix: true}
	}
	assert.Nil(t, offsetVia(dca19, []Leg{on(10), on(5), on(0)}))
	assert.Nil(t, offsetVia(dca19, nil))
	assert.Len(t, offsetVia(dca19, rnavY19), 6, "the runway itself is not one of them")
}
