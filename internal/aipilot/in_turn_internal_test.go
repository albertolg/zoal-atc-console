package aipilot

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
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
