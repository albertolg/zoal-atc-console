package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// denverTurning is an arrival to 35R in a simulated Denver (kden/10 and kden/12, 30 December
// 2026), in its turn onto a true heading it has read back, and one other.
func denverTurning(own, other placed, ontoFt, otherFt int, heading float64) *flownOn {
	a := denver35R(own.latitude, own.longitude, own.altitudeFt, own.track, own.knots)
	a.flying("other", other.latitude, other.longitude, other.altitudeFt, other.knots, other.track, otherFt)
	a.m.levels = recordedLevels{"other": {FlightID: "other", AltitudeFt: otherFt, Role: contract.RoleApproach}}
	a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 10000, Base: true}
	a.state.Assigned = &Assignment{ID: "last", AltitudeFt: ontoFt, HeadingDeg: int(heading + 8), HeadingTrueDeg: heading,
		At: a.input.OccurredAt.Add(-40 * time.Second), Heard: true, ReadBack: true}
	return a
}

func (a *flownOn) meets() bool {
	planned := a.m.foresee(context.Background(), a.state, a.input, float64(a.state.Assigned.AltitudeFt))
	for _, other := range a.m.others(context.Background(), a.input) {
		if _, lost := planned.loses(other, alertHorizon); lost {
			return true
		}
	}
	return false
}

// Each was turned away from another in the turn onto a heading that was clear of it. SWA264
// and UAL1256 at 17:16 then came within 0.4 and 1.6 miles of the one they were turned from.
func TestAnArrivalInItsTurnIsLookedAtAlongTheHeadingItReadBack(t *testing.T) {
	for name, a := range map[string]*flownOn{
		"SWA264 and UAL2772": denverTurning(placed{39.535511, -104.533289, 10000, 202.4, 244.4},
			placed{39.394862, -104.536084, 10712, 322.1, 205}, 10000, 10000, 270.5),
		"UAL1256 and SKW4749": denverTurning(placed{39.497810, -104.572220, 9000, 182.3, 240.6},
			placed{39.347507, -104.562107, 9500, 332.3, 196.3}, 9000, 9500, 270.5),
		"UAL1256 and SWA1645": denverTurning(placed{39.463164, -104.604928, 10900, 352.5, 276.6},
			placed{39.500833, -104.712671, 9000, 27.4, 194.8}, 9200, 9000, 160.5),
	} {
		assert.False(t, a.meets(), name)

		notTurned := *a
		notTurned.state.Assigned = nil
		assigned := *a.state.Assigned
		assigned.Heard, assigned.ReadBack = false, false
		notTurned.state.Assigned = &assigned
		assert.True(t, notTurned.meets(), "%s: it has not heard the heading", name)

		late := *a
		assigned.Heard, assigned.ReadBack = true, true
		assigned.At = a.input.OccurredAt.Add(-turningWindow)
		late.state.Assigned = &assigned
		assert.True(t, late.meets(), "%s: long enough to have turned, and it has not", name)
	}
}

// The way through a turn goes on from where it is, with no wait for words already said.
func TestTheWayThroughATurnBeginsWhereTheAircraftIs(t *testing.T) {
	ship := contract.AircraftState{LatitudeDeg: 39.5, LongitudeDeg: -104.5, HeadingDeg: 180, GroundTrackDeg: 180, GroundTrackKnown: true, GroundspeedKts: 240}
	path := throughTurn(ship, 270, func(rolled contract.AircraftState) contract.Path { return rolled.Straight() })
	at := ship.Position()
	assert.InDelta(t, 0, at.DistanceNM(path(0)), 0.01)
	early, later := path(10*time.Second), path(100*time.Second)
	assert.Less(t, early.LongitudeDeg, at.LongitudeDeg-0.002, "turning already")
	end := path(101 * time.Second)
	assert.InDelta(t, 270, later.BearingTo(end), 1.5)
	assert.InDelta(t, 240.0/3600, later.DistanceNM(end), 0.005)
	for elapsed := time.Duration(0); elapsed < 100*time.Second; elapsed += time.Second {
		here := path(elapsed)
		assert.Less(t, here.DistanceNM(path(elapsed+time.Second)), 0.09, "no step in it")
	}
}
