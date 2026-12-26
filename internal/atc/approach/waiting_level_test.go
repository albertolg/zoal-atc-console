package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At a simulated O'Hare every arrival to 27C was brought down to 5,000 feet at once,
// and those waiting for their base were level with the ones turning in. One waits a
// thousand feet above another that is down and near, and comes down with its base.
func TestAnArrivalWaitsAboveOneAlreadyDown(t *testing.T) {
	h, vector := vectoredArrival(t, with(relativeTo(6, 4, 279, 6000), another(10, 4, 279, 3000)), nil)
	assert.Contains(t, vector, "four thousand")
	require.Equal(t, 4000, approachState(t, h).Assigned.AltitudeFt)

	text, _ := observed(t, h.Advance(flown), with(relativeTo(9, 4, 279, 4000), another(13, 4, 279, 3000)))
	assert.NotContains(t, text, "descend", "still waiting")

	text, _ = observed(t, h.Advance(flown), with(relativeTo(14, 4, 279, 4000), another(18, 4, 279, 3000)))
	require.True(t, approachState(t, h).Vectoring.Base)
	assert.Contains(t, text, "descend and maintain three thousand")
}

// The rest of the descent comes without the base where the other has gone.
func TestAnArrivalComesDownWhenTheOneBelowHasGone(t *testing.T) {
	h, _ := vectoredArrival(t, with(relativeTo(3, 4, 279, 6000), another(7, 4, 279, 3000)), nil)
	require.Equal(t, 4000, approachState(t, h).Assigned.AltitudeFt)

	text, _ := observed(t, h.Advance(flown), relativeTo(6, 4, 279, 4000))
	assert.Contains(t, text, "descend and maintain three thousand")
}

func TestAnArrivalDoesNotWaitAbove(t *testing.T) {
	for name, other := range map[string]contract.Track{
		"one six miles off":            another(12.5, 4, 279, 3000),
		"one established on the final": another(8, 0, 99, 2900),
		"one that is not down yet":     another(10, 4, 279, 5000),
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := vectoredArrival(t, with(relativeTo(6, 4, 279, 6000), other), nil)
			assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)
		})
	}
}

// Where the arrivals to a parallel join their final at the level it would wait at, it
// does not wait there.
func TestAnArrivalDoesNotWaitWhereAParallelsArrivalsAre(t *testing.T) {
	for landing, wanted := range map[string]int{"09": 3000, "": 4000} {
		deps := at08R(requestingTheILS(), usField(ils08R), threshold08R)
		deps.Surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}}, parallelTo08R("09", -1)}}, true, nil
		})
		deps.Field = contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R", Arrivals: []string{"08R", landing}}, true, nil
		})
		h := placedAndCheckedIn(t, deps, with(relativeTo(6, 4, trueCourse08R+180, 6000), another(10, 4, 279, 3000)))
		assert.Equal(t, wanted, approachState(t, h).Assigned.AltitudeFt, "landing on %q too", landing)
	}
}
