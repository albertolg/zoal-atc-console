package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Queenstown's RNAV Z to 23 from UGPED, as cycle 2612 publishes it, and the end
// of the arrival that leads there. Its final turns until close to the
// threshold.
var (
	zqn23 = Runway{Ident: "23", Threshold: At(-45.0165444, 168.7577278),
		CourseDeg: BearingDeg(At(-45.0165444, 168.7577278), At(-45.02, 168.7356889)), ElevationFt: 1171}
	ladip, olbuk = At(-44.787077778, 168.566197222), At(-44.901233333, 168.654719444)
	mabga, ugped = At(-44.904144167, 168.737427778), At(-44.906541667, 168.806847222)
	osopu, qn774 = At(-44.911833333, 168.972205556), At(-44.938236111, 169.045794444)
	atvup, qn760 = At(-44.979633333, 169.068627778), At(-45.035772222, 169.004986111)
	apexa, larav = At(-45.027097222, 168.945530556), At(-45.004872222, 168.895027778)
	rnavZ23      = []Leg{
		{Path: "IF", Fix: ugped, HasFix: true, AltitudeFt: 10000, AltitudeRule: "+"},
		{Path: "TF", Fix: osopu, HasFix: true, AltitudeFt: 8700, AltitudeRule: "+"},
		{Path: "RF", Fix: qn774, HasFix: true, AltitudeFt: 7600, AltitudeRule: "+"},
		{Path: "RF", Fix: atvup, HasFix: true, AltitudeFt: 6700, AltitudeRule: "+"},
		{Path: "RF", Fix: qn760, HasFix: true, AltitudeFt: 5100, AltitudeRule: "+"},
		{Path: "RF", Fix: apexa, HasFix: true, AltitudeFt: 4200, AltitudeRule: "+"},
		{Path: "TF", Fix: larav, HasFix: true, AltitudeFt: 3300, AltitudeRule: "+"},
		{Path: "TF", Fix: zqn23.Threshold, HasFix: true, AltitudeFt: 1221},
	}
)

type queenstown struct{ field }

func (*queenstown) Runway(string, string) (Runway, bool) { return zqn23, true }
func (*queenstown) ApproachFrom(_, name, _, fix string) ([]Leg, bool) {
	if name == "R23-Y" && fix == "UGPED" {
		// Another approach from the same fix, straight on at OSOPU.
		return []Leg{rnavZ23[0], rnavZ23[1], {Path: "TF", Fix: larav, HasFix: true}, rnavZ23[7]}, true
	}
	return rnavZ23, name == "R23-Z" && fix == "UGPED"
}

// Cleared for another approach to the same runway, it flies that one.
func TestAnotherApproachToTheRunwayReplacesTheOneBeingFlown(t *testing.T) {
	f := Airborne(State{Position: Destination(ugped, 273, 14), AltitudeFt: 11400, HeadingDeg: 93, GroundspeedKts: 220}, a320)
	f.Obey(clearedZ23[:1], "NZQN", &queenstown{})
	zulu := len(f.final.now.Via)
	f.Advance(1)
	f.Obey(clearedZ23[:1], "NZQN", &queenstown{})
	require.Len(t, f.final.now.Via, zulu, "the same one again changes nothing")
	f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "R23-Y", Runway: "23", Fix: "UGPED"}}, "NZQN", &queenstown{})
	assert.Len(t, f.final.now.Via, 4, "the aircraft, UGPED, OSOPU and LARAV")
}

// The arcs are drawn from the fixes alone. The leg after the last arc checks
// them: it is published as a track of 278 magnetic, 302 true, and the arc into
// it has to arrive on that.
func TestATurnIsDrawnFromTheCourseItIsEnteredOn(t *testing.T) {
	path := &approachPath{}
	path.add(ugped, 0)
	path.add(osopu, 0)
	for _, fix := range []Point{qn774, atvup, qn760, apexa} {
		path.turn(fix, 0)
	}
	assert.InDelta(t, 302, path.course, 2)
	assert.InDelta(t, BearingDeg(apexa, larav), path.course, 2)
	for i := 1; i < len(path.points); i++ {
		assert.Less(t, DistanceNM(path.points[i-1], path.points[i]), 7.2)
	}
}

// flownZ23 flies the clearance to the ground, and is how near it came to each
// fix and its height there.
func flownZ23(t *testing.T, f *Flight) (nearest, height map[Point]float64) {
	t.Helper()
	nearest, height = map[Point]float64{}, map[Point]float64{}
	for range 2400 {
		// Kept as it is flown, so a console adopting it mid-turn flies it on.
		restored, err := Restore(f.Snapshot(), &queenstown{})
		require.NoError(t, err)
		f = restored
		f.Advance(1)
		for _, leg := range append([]Leg{{Fix: olbuk}, {Fix: mabga}}, rnavZ23...) {
			away := DistanceNM(f.State.Position, leg.Fix)
			if best, seen := nearest[leg.Fix]; !seen || away < best {
				nearest[leg.Fix], height[leg.Fix] = away, f.State.AltitudeFt
			}
		}
		if f.State.OnGround {
			break
		}
	}
	require.True(t, f.State.OnGround, "it landed")
	assert.Less(t, DistanceNM(f.State.Position, zqn23.Threshold), 0.6)
	return nearest, height
}

var clearedZ23 = []contract.Element{
	{Kind: contract.ElementClearedApproach, Procedure: "R23-Z", Runway: "23", Fix: "UGPED"},
	{Kind: contract.ElementClearedLand, Runway: "23"},
}

func TestAnApproachThatTurnsIsFlownFromTheArrival(t *testing.T) {
	start := Destination(ladip, BearingDeg(olbuk, ladip), 3)
	f := Airborne(State{Position: start, AltitudeFt: 13000, HeadingDeg: BearingDeg(ladip, olbuk), GroundspeedKts: 250}, a320)
	f.Altitude(11400)
	f.DescendVia([]Leg{{Path: "IF", Fix: ladip, HasFix: true, AltitudeFt: 11000, AltitudeRule: "+"}, {Path: "TF", Fix: olbuk, HasFix: true},
		{Path: "TF", Fix: mabga, HasFix: true}, {Path: "TF", Fix: ugped, HasFix: true}})
	f.Obey(clearedZ23, "NZQN", &queenstown{})
	nearest, height := flownZ23(t, f)
	for fix, miles := range nearest {
		assert.Less(t, miles, 0.5, "passed %v", fix)
	}
	for _, leg := range rnavZ23[:6] {
		assert.GreaterOrEqual(t, height[leg.Fix], leg.AltitudeFt-100, "over %v", leg.Fix)
	}
	assert.Greater(t, height[ugped], 11200.0, "kept at its level until the approach begins")
}

// On a heading it goes direct to the fix first, and the clearance said again
// after it has passed does not send it back.
func TestAnApproachIsJoinedDirectFromAHeading(t *testing.T) {
	west := Destination(ugped, 273, 14)
	f := Airborne(State{Position: west, AltitudeFt: 11400, HeadingDeg: 60, GroundspeedKts: 220}, a320)
	f.Heading(60)
	f.Obey(clearedZ23, "NZQN", &queenstown{})
	for range 360 {
		f.Advance(1)
	}
	f.Obey(clearedZ23[:1], "NZQN", &queenstown{})
	f.Obey(clearedZ23[1:], "NZQN", &queenstown{})
	nearest, _ := flownZ23(t, f)
	for _, fix := range []Point{qn774, atvup, qn760, apexa, larav} {
		assert.Less(t, nearest[fix], 0.5, "passed %v", fix)
	}
}
