package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type lit struct{ Beacon, Strobe, Taxi, Landing bool }

func lightsOf(s State) lit { return lit{s.Beacon, s.Strobe, s.TaxiLight, s.LandingLights} }

// A flight's lights go on and off as an airline's do: dark on the stand,
// beacon for the push, taxi light out to the runway, strobes on it, landing
// lights for the take-off and below ten thousand feet, the taxi light with
// the gear, and the runway lights off once it has landed and slowed. Before,
// every AI aircraft taxied, took off and landed with nothing but its beacon.
func TestAFlightsLightsFollowItsPhase(t *testing.T) {
	const dt = 0.25
	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)
	f := Parked(stand, 160, 374, a320)
	fly := func(seconds float64, until func() bool) {
		t.Helper()
		for i := 0; i < int(seconds/dt) && (until == nil || !until()); i++ {
			f.Advance(dt)
		}
	}
	f.Advance(dt)
	assert.Equal(t, lit{}, lightsOf(f.State), "parked: dark")

	f.Pushback([]Point{stand, Destination(stand, 160, 0.03)}, 340)
	f.Advance(dt)
	assert.Equal(t, lit{Beacon: true}, lightsOf(f.State), "pushing back: beacon")

	f.Taxi([]Point{hold, runway25.Threshold}, []Point{hold})
	fly(10, nil)
	assert.Equal(t, lit{Beacon: true, Taxi: true}, lightsOf(f.State), "taxiing")
	fly(600, func() bool { return f.Holding() })

	f.LineUp(runway25)
	f.Advance(dt)
	assert.Equal(t, lit{Beacon: true, Strobe: true, Taxi: true}, lightsOf(f.State), "entering the runway")
	fly(600, func() bool { return f.Phase == PhaseLinedUp })
	assert.Equal(t, lit{Beacon: true, Strobe: true, Taxi: true}, lightsOf(f.State), "lined up")

	f.TakeOff(runway25, 12000)
	f.Advance(dt)
	assert.Equal(t, lit{true, true, true, true}, lightsOf(f.State), "rolling")
	fly(200, func() bool { return f.Phase == PhaseAirborne })
	fly(90, nil)
	require.Zero(t, f.State.Gear)
	assert.Equal(t, lit{Beacon: true, Strobe: true, Landing: true}, lightsOf(f.State), "climbing, gear up")
	fly(900, func() bool { return f.State.AltitudeFt > LandingLightsBelowFt+500 })
	assert.Equal(t, lit{Beacon: true, Strobe: true}, lightsOf(f.State), "above ten thousand")

	f.Altitude(3000)
	f.Speed(160)
	fly(900, func() bool { return f.State.AltitudeFt == 3000 })
	assert.True(t, f.State.LandingLights, "below ten thousand")
	f.Approach(runway25)
	f.now.LandingCleared = true
	fly(1800, func() bool {
		if f.Phase == PhaseFinal && f.State.Gear > 0 {
			assert.True(t, f.State.TaxiLight, "taxi light with the gear")
		}
		return f.Phase != PhaseFinal
	})
	require.Equal(t, PhaseRollout, f.Phase)
	assert.Equal(t, lit{true, true, true, true}, lightsOf(f.State), "rolling out")
	fly(120, func() bool { return f.Phase != PhaseRollout })
	f.Advance(dt)
	assert.False(t, f.State.Strobe, "strobes off, slowed and leaving the runway")
	assert.False(t, f.State.LandingLights)
	assert.True(t, f.State.Beacon)
}
