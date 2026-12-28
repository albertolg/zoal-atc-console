package aipilot

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// GiveUpAfter is how long a call waits for a quiet channel before the pilot
// stops listening for a gap and tries again later (Backoff). It retries on a
// timer because the menu of a position the aircraft has not called may never
// change. A readback never gives up: the controller is waiting for it. Nor does
// a call that has given up once, which keeps its turn (inTurn) until it is
// made, nor one that goes before the others (precedence).
var GiveUpAfter = 20 * time.Second

// lookAgain is the longest a pilot waiting on a busy channel goes without
// looking at it again.
const lookAgain = time.Second

// HeldAfter is how long a pilot whose call goes before the others (precedence) waits
// for a quiet channel before the channel is held for it. On a busy one the controller has something to say to
// another aircraft the console flies in every gap: at O'Hare (kord/23, 28 December
// 2026) nine arrivals waited 13 to 22 minutes to check in with Approach, each while 41
// to 65 routine calls went first, and flew on over the field meanwhile.
var HeldAfter = 30 * time.Second

// waitingPilots holds a channel for the pilots who have waited HeldAfter. One name
// for all of them, because they already go in turn (inTurn). It is a next-up hold, so
// an instruction to a real pilot or one that keeps aircraft apart does not wait for it.
var waitingPilots = frequency.NextUpHolder("pilots")

// taxiToGate is the key of Ground's menu item an arrival asks for its taxi in with.
const taxiToGate = "taxi_gate"

// precedence is which calls go first on a busy channel, the highest before the rest.
// An aircraft in the air cannot stop and wait: an arrival that cannot reach Tower goes
// around. One that has landed stands on the exit until Ground taxies it in, and the
// next to land stops behind it on the runway. At Denver (kden/3, 28 December 2026)
// SWA2896 waited 16 minutes to ask, the taxiway ahead of it clear, behind departures
// asking to push back. Five aircraft stopped behind it, and runway 26 was blocked.
func precedence(airborne bool, call Action) int {
	switch {
	case airborne:
		return 2
	case call.Item.Key == taxiToGate:
		return 1
	}
	return 0
}

// onAQuietChannel is the presses due that may go now: each on a channel
// nobody is speaking on, marked as on the air for as long as it takes to say.
// One on a busy channel is put back until the channel is quiet, with a spread
// of its own so the pilots waiting do not all key up at the same instant, or
// let go once it has waited GiveUpAfter.
func (p *Pilots) onAQuietChannel(ctx context.Context, now time.Time, ready []work) []work {
	var out []work
	heardByAny := func(string, contract.FrequencyHz) bool { return true }
	if p.cfg.Audible != nil && len(ready) > 0 {
		heardByAny = p.cfg.Audible(ctx, now)
	}
	for _, w := range ready {
		channel := p.cockpit.Tuned(w.flightID)
		site := p.site(ctx, w.flightID)
		audible := heardByAny(w.flightID, channel)
		// The window kept for this aircraft's own readback is not a reason for
		// it to wait. Nor, for a readback, is an instruction to a real pilot
		// waiting for the channel: the answer to the last instruction comes
		// before the next one. Every other call waits behind that instruction.
		quiet, err := now, error(nil)
		if audible {
			except := []string{frequency.ReadbackHolder(w.flightID), waitingPilots}
			if w.action.Readback {
				except = append(except, frequency.AnyNextUp)
			}
			quiet, err = p.cfg.Occupancy.QuietFrom(ctx, channel, site, now, except...)
		}
		if err != nil {
			// If the record cannot be read, call anyway rather than never.
			p.log.Debug("ai pilot could not read the channel", "flight_id", w.flightID, "error", err)
			quiet = now
		}
		if audible && !quiet.After(now) && !p.heard(ctx, channel, site) {
			// No voice claims the channel, but a cockpit is still playing one.
			quiet = now.Add(lookAgain)
		}
		airborne := p.cockpit.airborne(w.flightID, now)
		p.mu.Lock()
		if !quiet.After(now) && audible && !w.action.Readback && !p.inTurn(w.flightID, channel, site, airborne) {
			quiet = now.Add(lookAgain)
		}
		hold := false
		m, found := p.minds[w.flightID]
		if !found || m.action.identity() != w.action.identity() || m.due.IsZero() {
			p.mu.Unlock()
			continue
		}
		if quiet.After(now) {
			if m.waiting.IsZero() {
				m.waiting = now
			}
			if m.wanted.IsZero() {
				m.wanted = now
			}
			m.from, m.airborne = site, airborne
			first := precedence(airborne, w.action) > 0
			hold = first && !w.action.Readback && now.Sub(m.wanted) >= HeldAfter
			if !w.action.Readback && !m.gaveUp && !first && now.Sub(m.waiting) >= GiveUpAfter {
				retry := Backoff(w.flightID + ":" + w.action.Item.Key + ":" + m.waiting.String())
				m.due, m.waiting, m.gaveUp = now.Add(retry), time.Time{}, true
				p.log.Info("ai pilot gave up on a busy channel", "flight_id", w.flightID,
					"key", w.action.Item.Key, "retry_in", retry)
			} else {
				// Look again when it falls quiet, and never later than
				// lookAgain from now: a claim can end early (a released
				// push-to-talk), and a long one must still be given up on.
				m.due = quiet.Add(Spread(w.flightID + ":" + w.action.Item.Key + ":" + quiet.String()))
				if look := now.Add(lookAgain); m.due.After(look) {
					m.due = look
				}
			}
			p.mu.Unlock()
			if hold {
				p.holdForPilots(ctx, channel, site, now)
			}
			continue
		}
		held := !m.wanted.IsZero() && now.Sub(m.wanted) >= HeldAfter
		m.mind, m.due = m.mind.Pressing(w.action), time.Time{}
		m.leaveLine()
		m.mind.PressedAt = now
		p.mu.Unlock()
		said := w.action.Item.Sentence
		if said == "" {
			said = w.action.Item.Label
		}
		// On the air for as long as it takes to say, where somebody is
		// listening to be kept off it.
		if audible {
			if err := p.cfg.Occupancy.Occupy(ctx, channel, site, frequency.PilotHolder(w.flightID),
				now.Add(contract.SayingFor(said))); err != nil {
				p.log.Debug("ai pilot could not mark the channel", "flight_id", w.flightID, "error", err)
			}
		}
		if held {
			// Made: whoever is next has the channel held again if they still wait.
			if err := p.cfg.Occupancy.Release(ctx, channel, waitingPilots); err != nil {
				p.log.Debug("channel held for pilots not given back", "frequency_hz", int64(channel), "error", err)
			}
		}
		// Keyed up: the window kept for its readback is used.
		p.endWindow(ctx, w.flightID, channel)
		out = append(out, w)
	}
	return out
}

// holdForPilots keeps a channel for a pilot who has waited HeldAfter, for as long as
// they go on looking for a gap.
func (p *Pilots) holdForPilots(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, now time.Time) {
	if err := p.cfg.Occupancy.Occupy(ctx, channel, site, waitingPilots, now.Add(frequency.NextUpWindow)); err != nil {
		p.log.Debug("channel not held for a pilot waiting", "frequency_hz", int64(channel), "error", err)
	}
}

// inTurn is whether no other pilot in range has been trying longer to make a
// call on the channel and is listening for a gap now, and none whose call goes
// before this one (precedence). Without the order a pilot who
// gave up came back behind every newcomer: at Atlanta one asked for taxi for
// over fourteen minutes from the middle of an apron. A pilot who has given up
// and not come back yet holds nobody up. Called with p.mu held.
func (p *Pilots) inTurn(flightID string, channel contract.FrequencyHz, site frequency.Site, airborne bool) bool {
	mine, found := p.minds[flightID]
	if !found {
		return true
	}
	rank := precedence(airborne, mine.action)
	for id, other := range p.minds {
		if id == flightID || other.due.IsZero() || other.waiting.IsZero() || other.wanted.IsZero() ||
			other.action.Kind != Press || other.action.Readback || other.mind.Tuned != channel ||
			!other.from.Reaches(site, channel) {
			continue
		}
		if ahead := precedence(other.airborne, other.action); ahead != rank {
			if ahead > rank {
				return false
			}
			continue
		}
		if mine.wanted.IsZero() || other.wanted.Before(mine.wanted) ||
			other.wanted.Equal(mine.wanted) && id < flightID {
			return false
		}
	}
	return true
}

// leaveLine forgets the wait for a call that was made or is no longer wanted.
func (m *pilotMind) leaveLine() {
	m.waiting, m.wanted, m.gaveUp = time.Time{}, time.Time{}, false
}

// site is where a pilot's aircraft is. One that cannot be read is a place not
// known, in range of everywhere.
func (p *Pilots) site(ctx context.Context, flightID string) frequency.Site {
	if p.cfg.Listeners == nil {
		return frequency.Site{}
	}
	record, found, err := p.cfg.Listeners.Get(ctx, flightID)
	if err != nil || !found {
		return frequency.Site{}
	}
	return record.Site()
}

// heard is whether everything said on a channel in range of site has played in
// every cockpit that can still hear it. Listeners that cannot be read are taken
// to be still listening.
func (p *Pilots) heard(ctx context.Context, channel contract.FrequencyHz, site frequency.Site) bool {
	if p.cfg.Hearings == nil {
		return true
	}
	heard, err := frequency.Heard(ctx, p.cfg.Hearings, channel, site, func(ctx context.Context, listener string) bool {
		if p.cfg.Listeners == nil {
			return true
		}
		record, found, err := p.cfg.Listeners.Get(ctx, listener)
		if err != nil {
			return true
		}
		return found && record.Addressable(channel, flight.DefaultFreshness, p.cfg.Now())
	})
	if err != nil {
		p.log.Debug("ai pilot could not read who owes the channel", "frequency_hz", int64(channel), "error", err)
	}
	return heard
}
