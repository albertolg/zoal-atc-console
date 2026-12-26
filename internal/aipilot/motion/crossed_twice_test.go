package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// thereAndBack is a field with a route over 27L, round and back over it, and then
// over 27C, as at O'Hare. 27L runs east and west.
type thereAndBack struct {
	field
	// unlined is a first crossing with no hold line drawn before it.
	unlined bool
}

var (
	runway27L = Runway{Ident: "27L", Threshold: At(41.98389, -87.8891), CourseDeg: 270}
	overTwice = []Point{
		At(41.986791, -87.924086), At(41.984716, -87.924082), At(41.983891, -87.924081), At(41.983097, -87.924079),
		At(41.982797, -87.924072), At(41.982796, -87.926474), At(41.983063, -87.926478), At(41.98389, -87.92648),
		At(41.984715, -87.92648), At(41.98679, -87.926486), At(41.986791, -87.930167), At(41.987473, -87.930166),
		At(41.988304, -87.930167), At(41.989123, -87.930168), At(41.9905, -87.930168),
	}
	first27L, second27L, only27C = overTwice[1], overTwice[6], overTwice[11]
)

func (*thereAndBack) Runway(_, ident string) (Runway, bool) { return runway27L, ident == "27L" }

func (p *thereAndBack) HoldShort(_ string, _ []Point, runways []string) []Point {
	lines := map[string][]Point{"27L": {first27L, second27L}, "27C": {only27C}}
	var out []Point
	for _, runway := range runways {
		if left := lines[runway]; len(left) > 0 {
			if !p.unlined || left[0] != first27L {
				out = append(out, left[0])
			}
			lines[runway] = left[1:]
		}
	}
	return out
}

func crossing(runway string) contract.Element {
	return contract.OnRunway(contract.ElementCrossRunway, runway)
}

// stoppedAtTheFirst is an aircraft on that route, stopped at the first line.
func stoppedAtTheFirst(t *testing.T, holdShort ...string) *Flight {
	t.Helper()
	f := Parked(overTwice[0], 180, 666, a320)
	told(f, &thereAndBack{}, contract.Element{Kind: contract.ElementTaxi, Fix: "Hanger", Route: overTwice, HoldShort: holdShort})
	require.Equal(t, first27L, nextStop(t, f))
	return f
}

// nextStop is the hold line the aircraft stops at next, or the end of its route.
func nextStop(t *testing.T, f *Flight) Point {
	t.Helper()
	advance(f, 600, func(f *Flight) bool {
		return f.State.GroundspeedKts == 0 && (f.Holding() || f.Phase == PhaseStopped)
	})
	require.Zero(t, f.State.GroundspeedKts)
	for _, at := range append([]Point{overTwice[len(overTwice)-1]}, first27L, second27L, only27C) {
		if DistanceNM(f.State.Position, at)*MetresPerNM <= PointReachedM+HoldShortStopM {
			return at
		}
	}
	return f.State.Position
}

func TestARunwayCrossedTwiceIsHeldShortOfTwice(t *testing.T) {
	f := stoppedAtTheFirst(t, "27L", "27L", "27C")
	told(f, &thereAndBack{}, crossing("27C"))
	require.Equal(t, first27L, nextStop(t, f), "a clearance for another runway releases nothing")

	told(f, &thereAndBack{}, crossing("27L"))
	require.Equal(t, second27L, nextStop(t, f))
	told(f, &thereAndBack{}, continueTaxi, crossing("27C"))
	require.Equal(t, second27L, nextStop(t, f))

	told(f, &thereAndBack{}, crossing("27L"))
	require.Equal(t, only27C, nextStop(t, f))
	told(f, &thereAndBack{}, crossing("27L"))
	require.Equal(t, only27C, nextStop(t, f))

	told(f, &thereAndBack{}, crossing("27C"))
	assert.Equal(t, overTwice[len(overTwice)-1], nextStop(t, f))
	assert.True(t, f.now.AtStand)
}

// Said again while the aircraft is crossing, or just across, a clearance is for the
// crossing it is making and not for the next one over the same runway.
func TestACrossingSaidAgainOnTheWayOverIsNotTheNextOne(t *testing.T) {
	for name, at := range map[string]Point{"at the line": first27L, "on the runway": overTwice[2], "at the far line": overTwice[3]} {
		t.Run(name, func(t *testing.T) {
			f := stoppedAtTheFirst(t, "27L", "27L", "27C")
			told(f, &thereAndBack{}, crossing("27L"))
			advance(f, 300, func(f *Flight) bool { return DistanceNM(f.State.Position, at)*MetresPerNM < 25 })
			told(f, &thereAndBack{}, crossing("27L"))
			assert.Equal(t, second27L, nextStop(t, f))
		})
	}
}

// Stopped in the queue a little short of its line, it is sent to Tower and can be
// cleared from there. It does not then stop at the line for good.
func TestACrossingGivenALittleShortOfTheSecondLineCounts(t *testing.T) {
	f := stoppedAtTheFirst(t, "27L", "27L", "27C")
	told(f, &thereAndBack{}, crossing("27L"))
	advance(f, 300, func(f *Flight) bool { return DistanceNM(f.State.Position, second27L)*MetresPerNM < 45 })
	require.False(t, f.Holding())
	told(f, &thereAndBack{}, crossing("27L"))
	assert.Equal(t, only27C, nextStop(t, f))
}

// A route given before each crossing was named has the runway once. It is flown as
// it was: one stop, one clearance.
func TestARouteThatNamesTheRunwayOnceStopsOnce(t *testing.T) {
	f := stoppedAtTheFirst(t, "27L")
	told(f, &thereAndBack{}, crossing("27L"))
	assert.Equal(t, overTwice[len(overTwice)-1], nextStop(t, f))
}

// With no line drawn before the first crossing, the only hold is the second one,
// and a clearance releases it.
func TestTheSecondLineIsReleasedWhereTheFirstIsNotDrawn(t *testing.T) {
	places := &thereAndBack{unlined: true}
	f := Parked(overTwice[0], 180, 666, a320)
	told(f, places, contract.Element{Kind: contract.ElementTaxi, Fix: "Hanger", Route: overTwice, HoldShort: []string{"27L", "27L"}})
	require.Equal(t, second27L, nextStop(t, f))
	told(f, places, crossing("27L"))
	assert.Equal(t, overTwice[len(overTwice)-1], nextStop(t, f))
}
