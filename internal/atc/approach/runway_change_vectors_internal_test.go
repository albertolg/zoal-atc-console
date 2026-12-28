package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// skw5109 is SKW5109 when the runway changed from 26 to 34L: turned off the CLASH5 to
// the downwind, 28 miles out and flying away on it.
func skw5109(t *testing.T) *flownOn {
	t.Helper()
	a := denverArrival("34L", 39.818952, -104.059883, 10000, 112.1, 210)
	a.input.Flight.Callsign = "SKW5109"
	a.told(Assignment{AltitudeFt: 10000, HeadingDeg: 105, HeadingTrueDeg: 112.1})
	a.state.Runway, a.state.FieldRunway = "26", "26"
	a.state.Vectoring = &Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Visual: true}
	require.NoError(t, a.state.apply(event(t, eventRunwayChanged, runwayChanged{From: "26", Runway: "34L"})))
	require.Nil(t, a.state.Vectoring)
	return a
}

func (a *flownOn) broughtBackToDenver(t *testing.T) bool {
	t.Helper()
	for range 18 {
		a.goesOn(t, 10*time.Second)
		if a.state.Vectoring != nil {
			return true
		}
	}
	return false
}

func TestAnArrivalOnVectorsIsVectoredToTheNewRunwayFromWhereItIs(t *testing.T) {
	a := skw5109(t)
	require.True(t, a.broughtBackToDenver(t), "it flew on for 266 miles")
	assert.Equal(t, "I34L", a.state.Vectoring.Ident)
	assert.False(t, a.state.OffArrival)
}

// One still flying its arrival when the runway changes goes on flying it.
func TestAnArrivalNotYetOnVectorsKeepsItsArrivalWhenTheRunwayChanges(t *testing.T) {
	a := skw5109(t)
	a.state.OffArrival = false
	assert.False(t, a.broughtBackToDenver(t))
}
