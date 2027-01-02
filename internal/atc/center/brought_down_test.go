package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// broughtDown is an aircraft coming down toward Hamilton, a given number of miles
// out.
func broughtDown(miles, altitudeFt float64) contract.WorldView {
	world := near(miles, altitudeFt)
	world.Ownship.VerticalSpeedFpm = -1800
	return world
}

// Three arrivals of a simulated Denver day, 1 January 2027, each on its way down
// when it was handed to the next centre position, which climbed it back to its
// cruise. The cruises here are even, for the way these fly.
func TestAnArrivalOnItsWayDownIsNotClimbedBackToItsCruise(t *testing.T) {
	for name, at := range map[string]struct {
		cruise, broughtTo int
		world             contract.WorldView
	}{
		"SKW5324, for Oklahoma City":   {38000, 18000, broughtDown(79, 25846)},
		"UAL1045, for Omaha":           {32000, 10000, broughtDown(75, 19467)},
		"SKW4759, for Sioux Falls":     {38000, 10000, broughtDown(139, 36076)},
		"level where it was sent down": {38000, 10000, near(60, 10000)},
	} {
		t.Run(name, func(t *testing.T) {
			handed := handedBy("CZUL_CTR", map[string]any{
				"callsign": "TEST123", "altitudeFt": at.broughtTo, "lowered": true,
			})
			said := checkInAt(t, departing(12000, at.cruise), at.world, &handed, nil)
			assert.Equal(t, "TEST123, radar contact.", said)
		})
	}
}

// SKW6099, the same day, brought down a thousand feet with 250 miles to go: the
// next centre gives it its cruise.
func TestAnAircraftBroughtDownFarFromItsDestinationGetsItsCruiseBack(t *testing.T) {
	handed := handedBy("CZUL_CTR", map[string]any{"callsign": "TEST123", "altitudeFt": 39000, "lowered": true})
	said := checkInAt(t, departing(12000, 40000), near(248, 39000), &handed, nil)
	assert.Equal(t, "TEST123, radar contact, climb and maintain flight level four zero zero.", said)
}

// A sector offered an aircraft on its way down takes it. It does not refuse it
// as one it would send back up for its cruise.
func TestTheSectorBelowTakesAnOfferedAircraftOnItsWayDown(t *testing.T) {
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}), Airspace: lowAndHigh(),
		Strips: departing(12000, 20000), Airports: fields(),
	}))
	require.NoError(t, err)
	h.Station(lowSector).Tune(lowSector.FrequencyHz).World(broughtDown(70, 17500))

	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationHandoffOffer, From: contract.RoleCenter, To: contract.RoleCenter,
		FromStation: highCentre.ID, Offer: "offer-1", Payload: []byte(`{"altitudeFt":10000,"lowered":true}`),
	})
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffAccepted, result.Coordination[0].Kind)
}
