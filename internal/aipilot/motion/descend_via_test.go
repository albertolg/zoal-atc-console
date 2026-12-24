package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival south of the aircraft, as a STAR publishes one: at or above
// FL240 at the first fix, between FL160 and lower at the second, at 11,000 at
// the third. UAL2177 read "descend via the COMIX two arrival" back into San
// Diego and flew it at FL350 to the field, because the legs were flown and
// their altitudes were not.
var (
	starFrom = At(36.0, -118.0)
	starA    = Destination(starFrom, 180, 60)
	starB    = Destination(starA, 180, 50)
	starC    = Destination(starB, 180, 30)
)

type arrivalField struct{ field }

func (*arrivalField) Procedure(_, name, _ string) ([]Leg, bool) {
	if name != "DNVIA1" {
		return nil, false
	}
	return []Leg{
		{Path: "IF", Fix: starA, HasFix: true, AltitudeFt: 24000, AltitudeRule: "+"},
		{Path: "TF", Fix: starB, HasFix: true, AltitudeFt: 16000, AltitudeRule: "B"},
		{Path: "TF", Fix: starC, HasFix: true, AltitudeFt: 11000, AltitudeRule: "@"},
	}, true
}

func cruising() *Flight {
	return Airborne(State{Position: starFrom, AltitudeFt: 35000, HeadingDeg: 180, GroundspeedKts: 450}, a320)
}

// passing flies the aircraft until it is within a mile of a fix and returns
// its altitude there.
func passing(t *testing.T, f *Flight, fix Point) float64 {
	t.Helper()
	advance(f, 3600, func(f *Flight) bool { return DistanceNM(f.State.Position, fix) < 1 })
	require.Less(t, DistanceNM(f.State.Position, fix), 1.0, "reached the fix")
	return f.State.AltitudeFt
}

func TestDescendViaFliesThePublishedAltitudes(t *testing.T) {
	f := cruising()
	f.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "DNVIA1"}}, "KSAN", &arrivalField{})

	advance(f, 60, nil)
	assert.Less(t, f.State.AltitudeFt, 35000.0, "started down")
	assert.GreaterOrEqual(t, passing(t, f, starA), 24000.0, "not below the floor at the first fix")
	assert.LessOrEqual(t, passing(t, f, starB), 16000.0, "at or below the top of the window at the second")
	assert.InDelta(t, 11000, passing(t, f, starC), 50, "at the third")

	advance(f, 300, nil)
	assert.InDelta(t, 11000, f.State.AltitudeFt, 50, "the arrival's last altitude is where it stays")
}

func TestClearedViaKeepsTheLevel(t *testing.T) {
	f := cruising()
	f.Obey([]contract.Element{{Kind: contract.ElementClearedArrival, Procedure: "DNVIA1"}}, "KSAN", &arrivalField{})
	assert.InDelta(t, 35000, passing(t, f, starB), 1, "a cleared via is the route and not the descent")
}

func TestAnAssignedAltitudeEndsTheDescendVia(t *testing.T) {
	f := cruising()
	f.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "DNVIA1"}}, "KSAN", &arrivalField{})
	advance(f, 60, nil)
	f.Obey([]contract.Element{contract.Maintain(contract.FeetOf(30000))}, "KSAN", &arrivalField{})
	assert.InDelta(t, 30000, passing(t, f, starC), 50, "held at the altitude assigned after it")
}

func TestADescendViaFliesOnTheSame(t *testing.T) {
	f := cruising()
	f.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "DNVIA1"}}, "KSAN", &arrivalField{})
	advance(f, 400, nil)
	fliesOnTheSame(t, f, 900, nil)
	assert.Less(t, f.State.AltitudeFt, 24000.0, "still descending via after the restore")
}

// runwayOnlyField publishes its arrival's legs only on a runway transition,
// as BOXUM7 into Toronto does: no common route, so no legs without a runway.
type runwayOnlyField struct{ field }

func (*runwayOnlyField) Procedure(_, name, runway string) ([]Leg, bool) {
	if name != "DNVIA1" || runway != "33L" {
		return nil, false
	}
	return (&arrivalField{}).Procedure("", name, runway)
}

func TestADescendViaFliesTheRunwayTransitionItWasClearedFor(t *testing.T) {
	f := cruising()
	f.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "DNVIA1", Runway: "33L"}}, "CYYZ", &runwayOnlyField{})
	assert.InDelta(t, 11000, passing(t, f, starC), 50, "down the runway transition's altitudes")
}

// POE420 was climbing to its cruise level when it read "descend via the BOXUM
// seven arrival" back into Toronto, found no legs, and climbed on to FL390.
func TestADescendViaNeverClimbs(t *testing.T) {
	climbing := func() *Flight {
		f := Airborne(State{Position: starFrom, AltitudeFt: 31000, HeadingDeg: 180, GroundspeedKts: 450, VerticalSpeedFPM: 2000}, a320)
		f.Altitude(39000)
		return f
	}

	unresolved := climbing()
	unresolved.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "NOSUCH1", Runway: "33L"}}, "CYYZ", &runwayOnlyField{})
	advance(unresolved, 300, nil)
	assert.LessOrEqual(t, unresolved.State.AltitudeFt, 31500.0, "no climb on to the cruise level")

	resolved := climbing()
	resolved.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "DNVIA1", Runway: "33L"}}, "CYYZ", &runwayOnlyField{})
	advance(resolved, 300, nil)
	assert.Less(t, resolved.State.AltitudeFt, 31000.0, "down toward the arrival")
}
