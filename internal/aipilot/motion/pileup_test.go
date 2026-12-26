package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// standing is an aircraft standing on the ground with a taxi to fly.
func standing(at Point, headingDeg float64, route, holds []Point) *Flight {
	f := &Flight{State: State{Position: at, HeadingDeg: headingDeg, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	f.Taxi(route, holds)
	return f
}

// together flies two aircraft side by side, each seeing the other as it was a
// step ago, and is the closest they came once they had been apart.
func together(a, b *Flight, seconds int) (closestApartM float64) {
	closestApartM = 1e9
	apart := false
	for range seconds * 4 {
		seenByA, seenByB := b.Neighbour(), a.Neighbour()
		seenByB.First = true
		a.Traffic([]Neighbour{seenByA})
		b.Traffic([]Neighbour{seenByB})
		a.Advance(0.25)
		b.Advance(0.25)
		gap := DistanceNM(a.State.Position, b.State.Position) * MetresPerNM
		apart = apart || gap > FollowM
		if apart {
			closestApartM = min(closestApartM, gap)
		}
	}
	return closestApartM
}

// UAL2771 stood at 27L with SKW5402 1.6 metres in front of it, both at the hold
// line and each to be cleared by itself. Whichever is cleared goes, and the
// other stays at the line.
func TestAnAircraftClearedOutOfAPileUpGoes(t *testing.T) {
	line, onward := At(41.984716, -87.91823), At(41.980, -87.9182)
	for name, cleared := range map[string]Point{
		"the one behind":   At(41.984774, -87.91823),
		"the one in front": At(41.98476, -87.91823),
	} {
		t.Run(name, func(t *testing.T) {
			other := At(41.98476, -87.91823)
			if cleared == other {
				other = At(41.984774, -87.91823)
			}
			goes := standing(cleared, 179.8, []Point{cleared, line, onward}, nil)
			holds := standing(other, 179.8, []Point{other, line, onward}, []Point{line})
			together(goes, holds, 180)
			assert.Greater(t, DistanceNM(goes.State.Position, cleared)*MetresPerNM, 200.0, "it left")
			assert.Less(t, DistanceNM(holds.State.Position, other)*MetresPerNM, 1.0, "still at the hold line")
		})
	}
}

// Two on top of each other can each be the one the other waits for: here one
// gives way at a join the other stands at, and the other follows it. One leaves,
// the other keeps its distance behind, and neither waits for ever.
func TestTwoInAPileUpWaitingForEachOtherLeaveOneAtATime(t *testing.T) {
	front := At(41.98, -87.91)
	back := metres(front, 270, 12)
	join, end := metres(front, 90, 40), metres(front, 90, 1500)
	for _, frontFirst := range []bool{true, false} {
		ahead := standing(front, 90, []Point{front, join, end}, nil)
		ahead.GiveWay(join)
		behind := standing(back, 90, []Point{back, join, end}, nil)
		closest := 0.0
		if frontFirst {
			closest = together(ahead, behind, 240)
		} else {
			closest = together(behind, ahead, 240)
		}
		assert.Greater(t, DistanceNM(ahead.State.Position, front)*MetresPerNM, 200.0, "front first: %v", frontFirst)
		assert.Greater(t, DistanceNM(behind.State.Position, back)*MetresPerNM, 200.0, "front first: %v", frontFirst)
		assert.Greater(t, closest, 50.0, "once apart they keep their distance")
		assert.Less(t, closest, 1e9, "they came apart")
	}
}

// However long it waits, a taxi does not drive through an aircraft it is not in
// a pile-up with, nor through a real pilot wherever they are.
func TestWaitingLongDoesNotLetATaxiThroughAnother(t *testing.T) {
	for name, ahead := range map[string]struct {
		metres  float64
		piloted bool
	}{
		"as close as a taxi stops": {55, false},
		"closer than one stops":    {25, false},
		"on top of a real pilot":   {5, true},
	} {
		t.Run(name, func(t *testing.T) {
			f, start := taxiingEast()
			f.Traffic([]Neighbour{{Piloted: ahead.piloted,
				State: State{Position: metres(start, 90, ahead.metres), HeadingDeg: 90, OnGround: true}}})
			for range 4 * 1800 {
				f.Advance(0.25)
			}
			assert.Less(t, DistanceNM(f.State.Position, start)*MetresPerNM, 1.0)
		})
	}
}

// One in a pile-up that begins to move is waited for again like any other.
func TestATaxiLeavingAPileUpWaitsForOneThatMoves(t *testing.T) {
	f, start := taxiingEast()
	inFront := Neighbour{State: State{Position: metres(start, 90, 10), HeadingDeg: 90, OnGround: true}}
	f.Traffic([]Neighbour{inFront})
	for range int(4 * (pileUpWaitS - 5)) {
		f.Advance(0.25)
	}
	assert.Zero(t, f.State.GroundspeedKts, "it waits a minute first")
	inFront.State.GroundspeedKts = 5
	f.Traffic([]Neighbour{inFront})
	for range 4 * 20 {
		f.Advance(0.25)
	}
	assert.Zero(t, f.State.GroundspeedKts, "the other is leaving")
	inFront.State.GroundspeedKts = 0
	f.Traffic([]Neighbour{inFront})
	for range 4 * 5 {
		f.Advance(0.25)
	}
	assert.Positive(t, f.State.GroundspeedKts, "it stopped again")
}

// A console that takes the aircraft over knows how long it has been in a
// pile-up, so handovers one after another do not hold it there.
func TestTheTimeInAPileUpIsHandedOver(t *testing.T) {
	f, start := taxiingEast()
	f.Traffic([]Neighbour{{State: State{Position: metres(start, 90, 10), HeadingDeg: 90, OnGround: true}}})
	for range 40 {
		f.Advance(0.25)
	}
	assert.InDelta(t, 10, twin(t, f).Snapshot().PiledS, 0.01)
}
