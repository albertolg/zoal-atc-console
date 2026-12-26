package aipilot

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// After an instruction that may be read back, the channel is kept silent for
// its aircraft (frequency.ReadbackHolder). Only the pilot knows whether it will
// use that silence, so the pilot gives it back: a call to contact the next
// position, a pushback or a hold offers no readback, and at Chicago each held
// the channel for the whole window with others waiting.

// answered gives the window back when the position's menu, decided after the
// pilot heard this generation, leaves it nothing to read back. An earlier menu
// says nothing about what was just heard, so only that one counts. Where it
// does not come, the window runs out by itself.
//
// The cockpit calls it from the loop that hears the radio, so no later
// transmission has been heard, and no later window opened, while it runs.
func (p *Pilots) answered(ctx context.Context, flightID string, generation uint64) {
	p.mu.Lock()
	m, found := p.minds[flightID]
	if !found || m.window == 0 || m.heardID != heardID(flightID, generation) || m.owesReadback(m.window) {
		p.mu.Unlock()
		return
	}
	channel := m.window
	m.window = 0
	p.mu.Unlock()
	p.endWindow(ctx, flightID, channel)
}

// left gives the window back for an aircraft whose session has ended. One
// handed to another console keeps it: its pilot there may still read back.
func (p *Pilots) left(ctx context.Context, flightID string) {
	p.mu.Lock()
	var channel contract.FrequencyHz
	if m, found := p.minds[flightID]; found {
		channel, m.window = m.window, 0
	}
	p.mu.Unlock()
	if channel != 0 {
		p.endWindow(ctx, flightID, channel)
	}
}

func (p *Pilots) endWindow(ctx context.Context, flightID string, channel contract.FrequencyHz) {
	if p.cfg.Occupancy == nil {
		return
	}
	if err := p.cfg.Occupancy.Release(ctx, channel, frequency.ReadbackHolder(flightID)); err != nil {
		p.log.Debug("ai pilot could not end its readback window", "flight_id", flightID, "error", err)
	}
}

// owesReadback is whether any seat on the channel offers a readback the pilot
// has not given.
func (m *pilotMind) owesReadback(channel contract.FrequencyHz) bool {
	for _, seat := range m.seats[channel] {
		for _, item := range seat.Menu.Items {
			if item.Readback && !m.mind.readIntoSilence(item) {
				return true
			}
		}
	}
	return false
}
