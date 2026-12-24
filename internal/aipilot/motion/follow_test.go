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

// At San Diego an A321 told to continue taxi rolled up the B763 waiting at the
// hold short and stopped inside it. A taxi stops behind the aircraft ahead.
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

// One facing this aircraft is head on, and two that each stopped for the
// other would stand there forever; one on the next taxiway over is not in
// the way at all.
func TestATaxiIsNotHeldByTrafficNotAheadInItsLane(t *testing.T) {
	for name, other := range map[string]func(Point) State{
		"head on": func(p Point) State { return State{Position: metres(p, 90, 300), HeadingDeg: 270, OnGround: true} },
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

// At Los Angeles UAL1768 came round the curve onto E17 toward SWA2527 at the
// 06R hold line. Off the nose the Southwest was beside the lane until the turn
// was done, and the United stopped with its nose under its tail. Along the
// route, it is ahead the whole way round.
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

// Into Toronto on 2 December ROU1701 and FJO67M pushed back at once onto the
// junction of Delta Victor and Delta and were both sent to 24R. ROU1701 saw
// the E550 47 metres along its route; FJO67M saw the B38M 32 metres off its
// nose. Each asked whether the other was waiting for it by looking only off
// the other's nose, where neither was, and both waited for ever. The two
// questions are the same question, asked the same way of each.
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

// At Minneapolis on 10 December FFT2166 came down the parallel taxiway and
// turned for the 30L hold line, where DAL506, a real pilot, was stopped at the
// corner. Shown only the console's own aircraft, it stopped inside the Delta.
// These are its route and the Delta's position from the live flight.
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
// not give way: an aircraft the console flies stops for them either way. Two
// of the console's own would each go on (above); a pilot is no such pair.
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
		// Toronto's junction above, the B38M flown by a person. Even with
		// its route known, which says the B38M is the one to wait, the AI
		// aircraft does not count on a person waiting.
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
