package motion

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The junction at O'Hare where AAL2419 and AAL947 stood 88 minutes, each told to
// give way there: the routes Ground gave them, up to Bravo, and where they stopped.
var (
	kordJoin   = At(41.977635, -87.895234)
	kordOnward = []Point{kordJoin, At(41.977639, -87.894332), At(41.97861, -87.894329), At(41.97894, -87.894207),
		At(41.979245, -87.893919), At(41.980242, -87.892308)}
	aal2419At    = At(41.977826, -87.895831)
	aal2419Route = slices.Concat([]Point{At(41.977839, -87.897543), At(41.977832188520075, -87.89668318164951),
		At(41.977826, -87.895902), At(41.977822, -87.895238)}, kordOnward)
	aal947At    = At(41.977143, -87.895238)
	aal947Route = slices.Concat([]Point{At(41.975134, -87.895249), At(41.975856, -87.895245), At(41.976754, -87.895241)}, kordOnward)
)

// givingWayAt is an aircraft standing on its route, told to give way at join.
func givingWayAt(at Point, headingDeg float64, route []Point, join Point) *Flight {
	f := standing(at, headingDeg, route, nil)
	f.GiveWay(join)
	return f
}

// kordPair is the two as they stood.
func kordPair() (aal2419, aal947 *Flight) {
	return givingWayAt(aal2419At, 90.5, aal2419Route, kordJoin), givingWayAt(aal947At, 0.3, aal947Route, kordJoin)
}

// sideBySide advances aircraft a quarter second at a time, each seeing the others
// as they were a step ago and the ones before it in the list going first. Each
// step is handed to look, which ends it by answering false.
func sideBySide(seconds int, look func() bool, all ...*Flight) {
	for range seconds * 4 {
		seen := make([]Neighbour, len(all))
		for i, f := range all {
			seen[i] = f.Neighbour()
		}
		for i, f := range all {
			var others []Neighbour
			for j, n := range seen {
				if n.First = j < i; j != i {
					others = append(others, n)
				}
			}
			f.Traffic(others)
		}
		for _, f := range all {
			f.Advance(0.25)
		}
		if !look() {
			return
		}
	}
}

func apartM(a, b *Flight) float64 {
	return DistanceNM(a.State.Position, b.State.Position) * MetresPerNM
}

func TestTwoGivingWayToEachOtherAtOneJunctionGoOneAtATime(t *testing.T) {
	for name, firstIs2419 := range map[string]bool{"AAL2419 first": true, "AAL947 first": false} {
		t.Run(name, func(t *testing.T) {
			aal2419, aal947 := kordPair()
			first, second := aal2419, aal947
			if !firstIs2419 {
				first, second = aal947, aal2419
			}
			closest := 1e9
			sideBySide(240, func() bool {
				closest = min(closest, apartM(first, second))
				if second.State.GroundspeedKts > 0 {
					require.Greater(t, first.taxi.now.Next, first.taxi.index(kordJoin), "the second waits until the first is through")
				}
				return true
			}, first, second)
			end := kordOnward[len(kordOnward)-1]
			assert.Less(t, DistanceNM(first.State.Position, end)*MetresPerNM, 20.0)
			assert.Greater(t, DistanceNM(second.State.Position, kordJoin)*MetresPerNM, 150.0)
			assert.Greater(t, closest, GiveWayStopM-5)
		})
	}
}

// Whichever console takes them over at any moment, the same one goes.
func TestAnotherConsoleSendsTheSameOneFirst(t *testing.T) {
	first, second := kordPair()
	steps := 0
	sideBySide(20, func() bool {
		if steps++; steps%3 == 0 {
			*first, *second = *twin(t, first), *twin(t, second)
		}
		require.Zero(t, second.State.GroundspeedKts)
		return true
	}, first, second)
	assert.Positive(t, first.State.GroundspeedKts)
}

// A real pilot told to give way may do anything, so both simulated aircraft, or
// the one, wait for as long as the pilot is there.
func TestARealPilotAtTheJunctionIsWaitedForHoweverLong(t *testing.T) {
	aal2419, aal947 := kordPair()
	for _, others := range [][]Neighbour{
		{{Piloted: true, State: aal947.State}},
		{aal947.Neighbour(), {Piloted: true, State: State{Position: metres(kordJoin, 90, 40), OnGround: true}}},
	} {
		aal2419.Traffic(others)
		for range 4 * 600 {
			aal2419.Advance(0.25)
		}
		assert.Equal(t, aal2419At, aal2419.State.Position)
	}
}

// The one that goes is never the one whose way on is past the nose of the other.
func TestTheOneWhoseWayIsClearGoesFirst(t *testing.T) {
	join := At(41.98, -87.91)
	south, east, west := metres(join, 180, 53), metres(join, 90, 53), metres(join, 270, 400)
	// Up from the south and right, onto the taxiway the other stands on.
	blocked := givingWayAt(south, 0, []Point{metres(join, 180, 300), join, metres(join, 90, 400)}, join)
	// Along it and straight on.
	free := givingWayAt(east, 270, []Point{metres(join, 90, 300), join, west}, join)
	sideBySide(30, func() bool {
		require.Zero(t, blocked.State.GroundspeedKts)
		return DistanceNM(free.State.Position, join)*MetresPerNM > 5
	}, blocked, free)
	assert.Less(t, DistanceNM(free.State.Position, join)*MetresPerNM, 15.0, "it went, though the other comes first")
}

// Each would leave by the way the other came: nobody goes, and Ground sorts it out.
func TestTwoNoseToNoseOverAJunctionBothStay(t *testing.T) {
	join := At(41.98, -87.91)
	a := givingWayAt(metres(join, 180, 53), 0, []Point{metres(join, 180, 300), join, metres(join, 90, 400)}, join)
	b := givingWayAt(metres(join, 90, 53), 270, []Point{metres(join, 90, 300), join, metres(join, 180, 400)}, join)
	sideBySide(120, func() bool {
		return assert.Zero(t, a.State.GroundspeedKts) && assert.Zero(t, b.State.GroundspeedKts)
	}, a, b)
}

// One that is not free to go is not one of two waiting for each other: told to
// hold position, giving way elsewhere, still rolling, or sent on by Ground.
func TestOnlyOneThatWouldGoIsPassed(t *testing.T) {
	for name, change := range map[string]func(f *Flight){
		"holding position":     func(f *Flight) { f.HoldPosition() },
		"giving way elsewhere": func(f *Flight) { f.GiveWay(aal947Route[2]) },
		"still rolling":        func(f *Flight) { f.State.GroundspeedKts = 5 },
		"sent on by Ground":    func(f *Flight) { f.taxi.now.Passing = "AAL2419" },
		"already going":        func(f *Flight) { f.taxi.now.GaveWay = true },
	} {
		t.Run(name, func(t *testing.T) {
			aal2419, aal947 := kordPair()
			change(aal947)
			aal2419.Traffic([]Neighbour{aal947.Neighbour()})
			for range 40 {
				aal2419.Advance(0.25)
			}
			assert.Zero(t, aal2419.State.GroundspeedKts)
		})
	}
}

// Three at one junction leave one at a time too.
func TestThreeGivingWayAtOneJunctionLeaveOneAtATime(t *testing.T) {
	join := At(41.98, -87.91)
	exit := metres(join, 270, 900)
	at := func(from float64) *Flight {
		return givingWayAt(metres(join, from, 53), Wrap360(from+180), []Point{metres(join, from, 300), join, exit}, join)
	}
	all := []*Flight{at(180), at(90), at(0)}
	sideBySide(400, func() bool {
		in := 0
		for _, f := range all {
			if DistanceNM(f.State.Position, join)*MetresPerNM < GiveWayStopM-10 {
				in++
			}
		}
		return assert.LessOrEqual(t, in, 1, "in the junction together")
	}, all...)
	for i, f := range all {
		assert.Greater(t, DistanceNM(f.State.Position, join)*MetresPerNM, 200.0, "%d", i)
	}
}
