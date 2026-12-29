package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// taxiingEast is an aircraft given a 600-metre taxi due east.
func taxiingEast() (*Flight, Point) {
	start := At(32.73, -117.19)
	f := &Flight{State: State{Position: start, HeadingDeg: 90, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	f.Taxi([]Point{start, metres(start, 90, 600)}, nil)
	return f, start
}

// A taxi stops behind the aircraft ahead in its lane.
func TestATaxiStopsBehindTheAircraftAhead(t *testing.T) {
	f, start := taxiingEast()
	waiting := State{Position: metres(start, 90, 300), HeadingDeg: 90, OnGround: true}
	f.Traffic([]Neighbour{{State: waiting}})
	for range 240 {
		f.Advance(0.25)
	}
	gap := DistanceNM(f.State.Position, waiting.Position) * MetresPerNM
	assert.Less(t, f.State.GroundspeedKts, 0.5, "stopped")
	assert.Greater(t, gap, 50.0, "behind it, not inside it")
	assert.Less(t, gap, FollowM+20, "and close behind")

	f.Traffic(nil)
	for range 120 {
		f.Advance(0.25)
	}
	assert.Greater(t, f.State.GroundspeedKts, 5.0, "it moves on when the way is clear")
}

// One on the next taxiway over is not in the way, nor is one on its stand. One that comes
// the other way is Ground's to sort out while it moves (standoff.go).
func TestATaxiIsNotHeldByTrafficNotAheadInItsLane(t *testing.T) {
	for name, other := range map[string]func(Point) State{
		"head on": func(p Point) State {
			return State{Position: metres(p, 90, 300), HeadingDeg: 270, GroundspeedKts: 10, OnGround: true}
		},
		"next taxiway": func(p Point) State {
			return State{Position: metres(metres(p, 90, 300), 0, 60), HeadingDeg: 90, OnGround: true}
		},
		"behind":   func(p Point) State { return State{Position: metres(p, 270, 40), HeadingDeg: 90, OnGround: true} },
		"airborne": func(p Point) State { return State{Position: metres(p, 90, 150), HeadingDeg: 90} },
	} {
		t.Run(name, func(t *testing.T) {
			f, start := taxiingEast()
			f.Traffic([]Neighbour{{State: other(start)}})
			for range 240 {
				f.Advance(0.25)
			}
			assert.Greater(t, DistanceNM(f.State.Position, start)*MetresPerNM, 400.0)
		})
	}
}

// Coming round a curve, the aircraft waiting past it is beside the lane off the
// nose until the turn is done. Along the route, it is ahead the whole way
// round.
func TestATaxiRoundACornerStopsBehindTheAircraftAhead(t *testing.T) {
	start := At(33.94, -118.41)
	corner := metres(start, 90, 300)
	end := metres(corner, 0, 200)
	f := &Flight{State: State{Position: start, HeadingDeg: 90, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	f.Taxi([]Point{start, corner, end}, nil)
	waiting := State{Position: metres(corner, 0, 50), HeadingDeg: 0, OnGround: true}
	f.Traffic([]Neighbour{{State: waiting}})
	for range 480 {
		f.Advance(0.25)
	}
	gap := DistanceNM(f.State.Position, waiting.Position) * MetresPerNM
	assert.Less(t, f.State.GroundspeedKts, 0.5, "stopped")
	assert.Greater(t, gap, 50.0, "behind it, not inside it")
}

// The aircraft waiting past a right angle can face a little more than a right angle
// away. UAL2333 drove up to 19 metres from UAL1643 at O'Hare's 27L.
func TestATaxiStopsBehindOneFacingPastARightAngleRoundTheCorner(t *testing.T) {
	start := At(33.94, -118.41)
	corner := metres(start, 90, 300)
	f := &Flight{State: State{Position: start, HeadingDeg: 90.1, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	f.Taxi([]Point{start, corner, metres(corner, 0, 200)}, nil)
	waiting := State{Position: metres(corner, 0, 16), HeadingDeg: 358.2, OnGround: true}
	f.Traffic([]Neighbour{{State: waiting}})
	for range 480 {
		f.Advance(0.25)
	}
	assert.Less(t, f.State.GroundspeedKts, 0.5, "stopped")
	assert.Greater(t, DistanceNM(f.State.Position, waiting.Position)*MetresPerNM, 50.0, "a gap behind it")
}

// Two converging on a junction do not both wait for each other: the one the
// other is pointed at goes.
func TestTwoTaxisConvergingOnAJunctionDoNotBothWait(t *testing.T) {
	junction := At(33.94, -118.41)
	fromWest := metres(junction, 270, 60)
	fromSouth := metres(junction, 180, 60)
	onward := metres(junction, 0, 400)
	a := &Flight{State: State{Position: fromWest, HeadingDeg: 90, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	a.Taxi([]Point{fromWest, junction, onward}, nil)
	b := &Flight{State: State{Position: fromSouth, HeadingDeg: 0, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	b.Taxi([]Point{fromSouth, junction, onward}, nil)
	for range 480 {
		a.Traffic([]Neighbour{b.Neighbour()})
		b.Traffic([]Neighbour{a.Neighbour()})
		a.Advance(0.25)
		b.Advance(0.25)
	}
	moved := DistanceNM(a.State.Position, fromWest)*MetresPerNM + DistanceNM(b.State.Position, fromSouth)*MetresPerNM
	assert.Greater(t, moved, 200.0, "one of them went")
}

// Two taxis converging on a junction, one 47 metres along the other's route and
// the other 32 metres off the first's nose. Which is ahead is judged the same
// way for both, so exactly one waits.
func TestTwoTaxisEachOnTheOthersRouteDoNotBothWait(t *testing.T) {
	rou := &Flight{State: State{Position: At(43.67937103386913, -79.60939927981252), HeadingDeg: 223.742490722701, OnGround: true},
		Perf: a320, Phase: PhaseStopped}
	rou.Taxi([]Point{At(43.679154, -79.609406), At(43.67877, -79.608907), At(43.67809937719282, -79.60802798611142),
		At(43.677383, -79.607089)}, nil)
	fjo := &Flight{State: State{Position: At(43.679119749961934, -79.60903686605747), HeadingDeg: 277.22103205070596, OnGround: true},
		Perf: a320, Phase: PhaseStopped}
	fjo.Taxi([]Point{At(43.679154, -79.609406), At(43.679177, -79.609657), At(43.679044, -79.609833),
		At(43.67851, -79.609854)}, nil)
	startROU, startFJO := rou.State.Position, fjo.State.Position
	for range 480 {
		rou.Traffic([]Neighbour{fjo.Neighbour()})
		fjo.Traffic([]Neighbour{rou.Neighbour()})
		rou.Advance(0.25)
		fjo.Advance(0.25)
	}
	moved := DistanceNM(rou.State.Position, startROU)*MetresPerNM + DistanceNM(fjo.State.Position, startFJO)*MetresPerNM
	assert.Greater(t, moved, 100.0, "one of them went")
}

// A taxi turning for a hold line stops behind a real pilot's aircraft stopped
// at the corner. The positions are recorded ones from Minneapolis.
func TestATaxiStopsBehindARealPilotAtTheHoldLine(t *testing.T) {
	route := []Point{At(44.877363, -93.207088), At(44.877162, -93.206619), At(44.875091, -93.201852), At(44.874816, -93.202088)}
	holdLine := route[3]
	dal506 := State{Position: At(44.87506, -93.2019596), HeadingDeg: 176, OnGround: true}
	fft2166 := func() *Flight {
		f := &Flight{State: State{Position: route[0], HeadingDeg: 121, OnGround: true}, Perf: a320, Phase: PhaseStopped}
		f.Taxi(route, []Point{holdLine})
		return f
	}

	unseen := fft2166()
	for range 480 {
		unseen.Advance(0.25)
	}
	require.Less(t, DistanceNM(unseen.State.Position, dal506.Position)*MetresPerNM, 30.0,
		"not shown the pilot, it taxis into them, as it did")

	seen := fft2166()
	seen.Traffic([]Neighbour{{State: dal506, Piloted: true}})
	for range 480 {
		seen.Advance(0.25)
	}
	gap := DistanceNM(seen.State.Position, dal506.Position) * MetresPerNM
	assert.Less(t, seen.State.GroundspeedKts, 0.5, "stopped")
	assert.Greater(t, gap, 50.0, "behind the pilot, not inside them")
}

// A person taxiing head on may not stop, and one converging on a junction may
// not give way: an aircraft the console flies stops for them either way, where
// it would go on for another of the console's own.
func TestATaxiWaitsForARealPilotWhoMayNotWaitForIt(t *testing.T) {
	t.Run("head on", func(t *testing.T) {
		f, start := taxiingEast()
		f.Traffic([]Neighbour{{State: State{Position: metres(start, 90, 300), HeadingDeg: 270, OnGround: true}, Piloted: true}})
		for range 240 {
			f.Advance(0.25)
		}
		assert.Less(t, DistanceNM(f.State.Position, start)*MetresPerNM, 250.0, "stopped short of them")
	})
	t.Run("nearer the junction", func(t *testing.T) {
		// The converging pair above, with the B38M flown by a person. Its known
		// route says the B38M is the one to wait, but the AI aircraft does not
		// count on a person waiting.
		rou := &Flight{State: State{Position: At(43.67937103386913, -79.60939927981252), HeadingDeg: 223.742490722701, OnGround: true},
			Perf: a320, Phase: PhaseStopped}
		rou.Taxi([]Point{At(43.679154, -79.609406), At(43.67877, -79.608907), At(43.67809937719282, -79.60802798611142),
			At(43.677383, -79.607089)}, nil)
		rou.Advance(0.25)
		fjo := &Flight{State: State{Position: At(43.679119749961934, -79.60903686605747), HeadingDeg: 277.22103205070596, OnGround: true},
			Perf: a320, Phase: PhaseStopped}
		fjo.Taxi([]Point{At(43.679154, -79.609406), At(43.679177, -79.609657), At(43.679044, -79.609833),
			At(43.67851, -79.609854)}, nil)
		pilot := rou.Neighbour()
		pilot.Piloted = true
		start := fjo.State.Position
		fjo.Traffic([]Neighbour{pilot})
		for range 240 {
			fjo.Advance(0.25)
		}
		assert.Less(t, DistanceNM(fjo.State.Position, start)*MetresPerNM, 5.0, "it waited for them")
	})
}

// DAL1704 at a simulated Atlanta was given a route 23 metres on and then back
// the way it came, round an aircraft 66 metres ahead that was not going to
// move, and never moved itself.
func TestATaxiSentBackIsNotHeldByTheAircraftItTurnsAwayFrom(t *testing.T) {
	taxi := func(turnsM, aheadM float64) float64 {
		start := At(33.641682, -84.430644)
		f := &Flight{State: State{Position: start, HeadingDeg: 180, OnGround: true}, Perf: a320, Phase: PhaseStopped}
		turn := metres(start, 180, turnsM)
		f.Taxi([]Point{start, turn, metres(turn, 0, 400)}, nil)
		f.Traffic([]Neighbour{{State: State{Position: metres(start, 180, aheadM), HeadingDeg: 180, OnGround: true}}})
		for range 240 {
			f.Advance(0.25)
		}
		return DistanceNM(f.State.Position, metres(turn, 0, 400)) * MetresPerNM
	}
	assert.Less(t, taxi(23, 66), 200.0, "it turns round and goes")
	assert.Greater(t, taxi(23, 35), 300.0, "with no room to turn round behind it, it still waits")
}

// UAL2610 at a simulated O'Hare was routed round UAL751: its way turned 77 degrees
// right 18 metres on, and UAL751 stood 48 metres past the turn. It never went, and
// kept a route across the whole field reserved for 100 minutes.
func TestATaxiThatTurnsOffIsNotHeldByTheAircraftPastTheTurn(t *testing.T) {
	taxi := func(at Point) float64 {
		start := At(41.981727, -87.910544)
		turn := At(41.981637, -87.910725)
		f := &Flight{State: State{Position: start, HeadingDeg: 236.4, OnGround: true}, Perf: a320, Phase: PhaseStopped}
		f.Taxi([]Point{start, turn, metres(turn, 313, 400)}, nil)
		f.Traffic([]Neighbour{{State: State{Position: at, HeadingDeg: 214.8, OnGround: true}}})
		for range 240 {
			f.Advance(0.25)
		}
		return DistanceNM(f.State.Position, metres(turn, 313, 400)) * MetresPerNM
	}
	assert.Less(t, taxi(At(41.981351, -87.911155)), 200.0, "it turns off and goes")
	assert.Greater(t, taxi(metres(At(41.981637, -87.910725), 236.4, 15)), 350.0, "one standing at the turn is still waited for")
}

// UAL336 at a simulated Los Angeles was lined up on 24L with FFT1184 standing
// at the next entry, 60 metres away and just off its nose. It waited for an
// aircraft its own route turned away from, and FFT1184 was waiting for it.
func TestALineUpIsNotHeldByTheAircraftAtTheNextEntry(t *testing.T) {
	runway := Runway{Threshold: At(33.950222, -118.401489), CourseDeg: 263}
	start, next := At(33.94914, -118.401269), At(33.94943, -118.400716)
	lineUp := func(at Point) *Flight {
		f := &Flight{State: State{Position: start, HeadingDeg: 83.1, OnGround: true}, Perf: a320, Phase: PhaseStopped}
		f.Traffic([]Neighbour{{State: State{Position: at, HeadingDeg: 34.8, OnGround: true}}})
		f.LineUp(runway)
		advance(f, 120, func(f *Flight) bool { return f.Phase == PhaseLinedUp })
		return f
	}
	assert.Equal(t, PhaseLinedUp, lineUp(next).Phase, "it goes round onto the runway")

	onTheWay := metres(start, BearingDeg(start, runway.Threshold), 60)
	assert.NotEqual(t, PhaseLinedUp, lineUp(onTheWay).Phase, "one on its own way there is still waited for")
}
