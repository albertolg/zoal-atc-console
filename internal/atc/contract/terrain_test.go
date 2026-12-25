package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func vectoredAircraft() contract.AircraftState {
	return contract.AircraftState{
		LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: 5000, GroundspeedKts: 150, HeadingDeg: 350,
	}
}

func TestAVectorIsFlownThroughItsTurnTheShortWayRound(t *testing.T) {
	aircraft := vectoredAircraft()
	path := aircraft.Vectored(80)

	before := path(12 * time.Second)
	aircraftPosition := aircraft.Position()
	assert.InDelta(t, 350, aircraftPosition.BearingTo(before), 0.5, "it flies on while the words are said")

	// Ninety degrees at standard rate is thirty seconds.
	out := path(42 * time.Second)
	later := path(102 * time.Second)
	assert.InDelta(t, 80, out.BearingTo(later), 0.5, "rolled out on the heading")
	assert.InDelta(t, 2.5, out.DistanceNM(later), 0.05, "a minute at 150 knots")
	assert.Greater(t, out.LongitudeDeg, before.LongitudeDeg, "it turned right, not the long way round")
}

// In a crosswind the heading differs from the track, so where the track is
// known the turn is measured from it. Measured from the heading, the path would
// be laid over the wrong ground.
func TestACrabbedAircraftIsTurnedFromWhereItIsGoing(t *testing.T) {
	aircraft := vectoredAircraft()
	// Heading 350 and tracking 020: thirty degrees of crab into a wind from the
	// left.
	aircraft.GroundTrackKnown = true
	aircraft.GroundTrackDeg = 20

	path := aircraft.Vectored(80)

	here := aircraft.Position()
	flying := path(12 * time.Second)
	assert.InDelta(t, 20, here.BearingTo(flying), 0.5,
		"it flies on along the course it is flying, not the one its nose points")

	// From 020 to 080 is sixty degrees, twenty seconds at standard rate, so it
	// has rolled out by thirty-two. Measured from the heading it would still be
	// turning.
	rolledOut, next := path(32*time.Second), path(33*time.Second)
	assert.InDelta(t, 80, rolledOut.BearingTo(next), 0.5)
}

func TestAFastAircraftTurnsSlowerThanStandardRate(t *testing.T) {
	slow, fast := vectoredAircraft(), vectoredAircraft()
	fast.GroundspeedKts = 480
	// Forty-two seconds in, the slow one has finished the turn and the fast one
	// has not.
	heading := func(a contract.AircraftState) float64 {
		path := a.Vectored(80)
		now := path(42 * time.Second)
		return now.BearingTo(path(43 * time.Second))
	}
	assert.InDelta(t, 80, heading(slow), 1)
	assert.Less(t, heading(fast), 60.0)
}

func TestAPathIsSampledToItsEnd(t *testing.T) {
	aircraft := vectoredAircraft()
	path := aircraft.Straight()
	points := path.For(25 * time.Second)
	assert.Len(t, points, 4)
	assert.Equal(t, path(0), points[0])
	assert.Equal(t, path(25*time.Second), points[3])
	assert.Len(t, path.For(0), 1, "no time ahead is the point itself")
}

func TestAClimbTheGroundDependsOnIsTheMinimumGradient(t *testing.T) {
	aircraft := vectoredAircraft()
	// 150 knots for a minute is two and a half miles, at 200 feet a mile.
	assert.InDelta(t, 5500, aircraft.ClimbedTo(10_000, time.Minute), 1)
	assert.InDelta(t, 5200, aircraft.ClimbedTo(5200, time.Minute), 1, "no higher than the level it was given")
	assert.InDelta(t, 5000, aircraft.ClimbedTo(3000, time.Minute), 1, "a descent is not a climb")
}

// A flight level is a pressure altitude, so on a low-pressure day it is nearer
// the ground than the same altitude in feet.
func TestAFlightLevelIsLowerOnALowPressureDay(t *testing.T) {
	low := contract.AircraftState{AltitudeFtMSL: 9000, PressureAltitudeFt: 10000, PressureAltitudeKnown: true}
	assert.InDelta(t, 11000, low.AboveSeaFt(12000, true), 1)
	assert.InDelta(t, 12000, low.AboveSeaFt(12000, false), 1, "an altitude is on the local setting")

	high := contract.AircraftState{AltitudeFtMSL: 11000, PressureAltitudeFt: 10000, PressureAltitudeKnown: true}
	assert.InDelta(t, 12000, high.AboveSeaFt(12000, true), 1, "never counted on to be higher")
	assert.InDelta(t, 12000, (&contract.AircraftState{AltitudeFtMSL: 9000}).AboveSeaFt(12000, true), 1, "none reported")
}
