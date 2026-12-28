package aipilot

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// Delta 2071 at Atlanta gave up on a busy Ground twelve times while pilots who
// had only just tuned in were answered.
func TestThePilotWhoHasTriedLongestCallsFirst(t *testing.T) {
	const ground = contract.FrequencyHz(121_900_000)
	now := time.Date(2026, 12, 25, 14, 30, 0, 0, time.UTC)
	listening := func(wanted time.Time) *pilotMind {
		return &pilotMind{mind: Mind{Tuned: ground}, action: Action{Kind: Press},
			due: now, waiting: now, wanted: wanted, gaveUp: true}
	}
	newcomer := &pilotMind{mind: Mind{Tuned: ground}, action: Action{Kind: Press}, due: now}
	p := &Pilots{minds: map[string]*pilotMind{
		"DAL2071": listening(now.Add(-14 * time.Minute)),
		"DAL1708": listening(now.Add(-3 * time.Minute)),
		"DAL600":  newcomer,
	}}
	turn := func(id string) bool { return p.inTurn(id, ground, frequency.Site{}, p.minds[id].airborne) }

	assert.True(t, turn("DAL2071"))
	assert.False(t, turn("DAL1708"))
	assert.False(t, turn("DAL600"), "a newcomer waits behind those already trying")

	// An arrival goes before everybody on the ground.
	newcomer.airborne = true
	assert.True(t, turn("DAL600"))
	newcomer.waiting, newcomer.wanted = now, now
	assert.False(t, turn("DAL2071"))
	*newcomer = pilotMind{mind: Mind{Tuned: ground}, action: Action{Kind: Press}, due: now}

	// One that has given up and is not listening holds nobody up.
	p.minds["DAL2071"].waiting = time.Time{}
	assert.True(t, turn("DAL1708"))

	// Nor does one on another channel, or one reading back.
	p.minds["DAL1708"].mind.Tuned = 121_750_000
	assert.True(t, turn("DAL600"))
	p.minds["DAL1708"].mind.Tuned, p.minds["DAL1708"].action.Readback = ground, true
	assert.True(t, turn("DAL600"))

	// Once it has called, its place is gone.
	p.minds["DAL2071"].leaveLine()
	assert.True(t, p.minds["DAL2071"].wanted.IsZero())
}

// SWA2896 left runway 26 at Denver at minute 113.4 of kden/3 and asked for its taxi at
// 129.8, behind departures at their gates that had waited longer.
func TestAnArrivalOffTheRunwayCallsBeforeADepartureAtItsGate(t *testing.T) {
	const ground = contract.FrequencyHz(127_500_000)
	now := time.Date(2026, 12, 28, 8, 35, 0, 0, time.UTC)
	listening := func(key string, wanted time.Time) *pilotMind {
		return &pilotMind{mind: Mind{Tuned: ground}, due: now, waiting: now, wanted: wanted,
			action: Action{Kind: Press, Item: panel.PilotMenuItem{Key: key}}}
	}
	p := &Pilots{minds: map[string]*pilotMind{
		"departure": listening("pushback", now.Add(-10*time.Minute)),
		"SWA2896":   listening("taxi_gate", now.Add(-time.Minute)),
	}}
	turn := func(id string) bool { return p.inTurn(id, ground, frequency.Site{}, p.minds[id].airborne) }

	assert.True(t, turn("SWA2896"))
	assert.False(t, turn("departure"))

	// Between two arrivals, the one that has waited longest.
	p.minds["SWA989"] = listening("taxi_gate", now.Add(-3*time.Minute))
	assert.False(t, turn("SWA2896"))
	assert.True(t, turn("SWA989"))

	// An aircraft in the air still goes before both.
	p.minds["inbound"] = listening("check_in", now)
	p.minds["inbound"].airborne = true
	assert.False(t, turn("SWA989"))
	assert.True(t, turn("inbound"))
}
