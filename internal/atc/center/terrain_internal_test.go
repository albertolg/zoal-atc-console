package center

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The ground off the simulator's mesh, and the arithmetic between an assigned
// heading and the way the aircraft is actually going (docs/architecture/terrain.md).

// An assigned heading is magnetic and the mesh is not, so the heading is made
// true before the ground under it is asked for. With no variation installed it
// is the way the aircraft is already going: it is on the heading by the time
// this position has it, and thirteen degrees at Ottawa is further out than its
// track.
func TestAnAssignedHeadingIsMadeTrueBeforeTheGroundIsAsked(t *testing.T) {
	own := contract.AircraftState{LatitudeDeg: 45.3, LongitudeDeg: -75.7,
		HeadingDeg: 90, GroundTrackDeg: 96, GroundTrackKnown: true}

	without := &Module{}
	assert.Equal(t, 96.0, without.trueHeading(context.Background(), own, 90),
		"no variation, so the track the aircraft is already flying")

	west := &Module{magnetic: contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
		return -13, true, nil
	})}
	assert.Equal(t, 77.0, west.trueHeading(context.Background(), own, 90), "thirteen degrees west")

	// A wrap past north is still a heading.
	east := &Module{magnetic: contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
		return 20, true, nil
	})}
	assert.Equal(t, 30.0, east.trueHeading(context.Background(), own, 10))

	// Where the variation is not found the track is used rather than a guess.
	unknown := &Module{magnetic: contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
		return 0, false, nil
	})}
	assert.Equal(t, 96.0, unknown.trueHeading(context.Background(), own, 90))
}

// The way the aircraft is moving is its ground track where the client sends
// one, and its heading where it does not: an aircraft in a turn is not going
// where its nose points.
func TestTheTrackIsTheTrackAndOnlyTheHeadingWhereThereIsNone(t *testing.T) {
	turning := contract.AircraftState{HeadingDeg: 90, GroundTrackDeg: 96, GroundTrackKnown: true}
	assert.Equal(t, 96.0, trackOf(turning))

	older := contract.AircraftState{HeadingDeg: 90, GroundTrackDeg: 0}
	assert.Equal(t, 90.0, trackOf(older), "no track reported, so the heading")
}

// A minimum is a level this position gives, so it is the thousand at or above
// it. At a flight level the aircraft flies a pressure altitude, and comparing
// that with the mesh has to go through the sea level it reads at.
func TestAMinimumIsRoundedUpToALevelTheAircraftCanFly(t *testing.T) {
	for feet, want := range map[int]int{0: 0, 1: 1000, 999: 1000, 1000: 1000, 1001: 2000, 19400: 20000} {
		assert.Equal(t, want, thousandAbove(feet), "%d feet", feet)
	}

	standard := contract.AircraftState{AltitudeFtMSL: 38000, PressureAltitudeKnown: true, PressureAltitudeFt: 38000}
	assert.Equal(t, 20000, levelOver(standard, 19400))
	assert.Equal(t, 20000, levelOver(standard, 20000), "already at it")

	// On a day of low pressure an aircraft at FL380 on standard is nearer the
	// ground than it reads, so the level has to be higher than the readout
	// suggests.
	cold := contract.AircraftState{AltitudeFtMSL: 38000, PressureAltitudeKnown: true, PressureAltitudeFt: 37692}
	assert.Greater(t, aboveSea(cold, 38000), aboveSea(standard, 38000)-1000,
		"the readout is not the height above the sea")
}

// A climb is projected at the rate every aircraft is taken to climb at, and
// looked at past the moment it is level, but never further than a straight line
// means anything.
func TestAClimbIsProjectedToWhereItLevelsOff(t *testing.T) {
	climbing := contract.AircraftState{AltitudeFtMSL: 10000, GroundspeedKts: 300}

	// Two thousand feet at two thousand a minute is a minute, plus the horizon.
	assert.Equal(t, levelledHorizon+time.Minute, levellingOff(climbing, 12000))
	assert.Equal(t, levellingOff(climbing, 8000), levellingOff(climbing, 12000),
		"a descent is projected as far as a climb of the same size")

	assert.Equal(t, longestHorizon, levellingOff(climbing, 60000), "the prediction stops being a straight line")
}
