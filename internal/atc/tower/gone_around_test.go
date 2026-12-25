package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// westbound is an aircraft at a recorded place over O'Hare.
func westbound(latitude, longitude, altitudeFt, kts, heading float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt,
		HeadingDeg: heading, GroundspeedKts: kts,
	}}
}

// RPA3487 at O'Hare was told to continue, was not cleared to land, and went
// around by itself. The next report Tower decided on was two and a half minutes
// after the last, with the aircraft three miles past the threshold, climbing
// away. It was cleared to land, and flew round into the arrival behind it.
func TestAnArrivalThatWentAroundUnseenIsNotClearedToLand(t *testing.T) {
	runways := newAuthority()
	own := &arrival{id: "RPA3487", runway: "27C", out: 6.76, altitudeFt: 2900, kts: 170}
	ahead := &arrival{id: "UAL1", runway: "27C", out: 1.5, altitudeFt: 1200, kts: 135}
	h := chicago(t, runways, own)
	require.Contains(t, says(t, h, own.seeing(ahead), true), "continue")
	require.NotNil(t, towerState(t, h).Continuing)

	// 3.46 miles past the threshold, 1,649 metres to one side, at 3,183 feet.
	said := says(t, h, westbound(42.0030, -87.9654, 3183, 250, 286), false)
	assert.NotContains(t, said, "cleared to land")
	assert.Contains(t, said, "contact Approach")
	state := towerState(t, h)
	assert.Nil(t, state.Continuing)
	assert.Nil(t, state.Clearance)
	assert.Equal(t, string(contract.RoleApproach), state.HandedTo)
	_, held := runways.Held("KORD", "09C/27C")
	assert.False(t, held)
}

// The same with a landing clearance: it ends, and the runway goes back.
func TestAClearedArrivalSeenMilesPastTheRunwayLosesItsClearance(t *testing.T) {
	runways := newAuthority()
	own := &arrival{id: "RPA3487", runway: "27C", out: 5, altitudeFt: 2300, kts: 140}
	h := chicago(t, runways, own)
	require.Contains(t, says(t, h, own.seeing(), true), "cleared to land")

	assert.Contains(t, says(t, h, westbound(42.0030, -87.9654, 3183, 250, 286), false), "contact Approach")
	assert.Nil(t, towerState(t, h).Clearance)
	_, held := runways.Held("KORD", "09C/27C")
	assert.False(t, held, "the runway is given back")
}

// An arrival sent around that has not said so is told what to fly once it is
// seen past the threshold and high.
func TestAnArrivalSentAroundThatSaysNothingIsStillSentToApproach(t *testing.T) {
	own := &arrival{id: "SKW6204", runway: "27C", out: 2.8, altitudeFt: 1600, kts: 132}
	ahead := &arrival{id: "SKW5414", runway: "27C", out: 2.4, altitudeFt: 1450, kts: 132}
	h := chicago(t, newAuthority(), own)
	require.Contains(t, says(t, h, own.seeing(ahead), true), "go around")

	assert.Empty(t, says(t, h, own.seeing(), false), "still short of the runway")
	assert.Contains(t, says(t, h, westbound(41.9882, -87.9100, 2400, 160, 270), false), "contact Approach")
	assert.Empty(t, says(t, h, westbound(41.9882, -87.9300, 3000, 180, 270), false), "said once")
}

// An arrival on the downwind is past the threshold and high too. It has not been
// on the final, and has not gone around, nor has one that was on it a circuit ago.
func TestAnArrivalOnTheDownwindHasNotGoneAround(t *testing.T) {
	own := &arrival{id: "N77NG", runway: "27C", out: 5, altitudeFt: 2300, kts: 110}
	downwind := westbound(42.0382, -87.9100, 2000, 110, 90)

	h := chicago(t, newAuthority(), own)
	require.Contains(t, says(t, h, downwind, true), "cleared to land")
	assert.Empty(t, says(t, h, downwind, false))
	require.NotNil(t, towerState(t, h).Clearance)

	own.out = 7
	again := chicago(t, newAuthority(), own)
	require.Contains(t, says(t, again, own.seeing(), true), "continue")
	require.Equal(t, "27C", towerState(t, again).OnFinal)
	require.Contains(t, says(t, again, downwind, true), "cleared to land")
	assert.Empty(t, says(t, again, downwind, false))
	require.NotNil(t, towerState(t, again).Clearance)
}

// A pilot told to continue who says they are going around is owed no landing
// clearance, at a field with no Approach to send them to as well.
func TestGoingAroundEndsAContinue(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "inbound_report", Confidence: 0.95, Slots: map[string]string{"runway": "25", "request": "full_stop"}},
		{Intent: "going_around", Confidence: 0.95},
	}}
	h := working(t, "CYND", "CYND_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	_, err := h.World(at("ninemileswest", false)).Pilot(context.Background(), "inbound runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Continuing)
	_, err = h.Pilot(context.Background(), "going around")
	require.NoError(t, err)
	assert.Nil(t, towerState(t, h).Continuing)
}
