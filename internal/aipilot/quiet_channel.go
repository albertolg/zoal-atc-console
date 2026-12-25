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
// made, or an aircraft in the air, which cannot stop and wait.
var GiveUpAfter = 20 * time.Second

// lookAgain is the longest a pilot waiting on a busy channel goes without
// looking at it again.
const lookAgain = time.Second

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
			except := []string{frequency.ReadbackHolder(w.flightID)}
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
			if !w.action.Readback && !m.gaveUp && !airborne && now.Sub(m.waiting) >= GiveUpAfter {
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
			continue
		}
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
		// Keyed up: the window kept for its readback is used.
		if err := p.cfg.Occupancy.Release(ctx, channel, frequency.ReadbackHolder(w.flightID)); err != nil {
			p.log.Debug("ai pilot could not end its readback window", "flight_id", w.flightID, "error", err)
		}
		out = append(out, w)
	}
	return out
}

// inTurn is whether no other pilot in range has been trying longer to make a
// call on the channel and is listening for a gap now. One in the air goes
// before any on the ground: an arrival that cannot reach Tower goes around.
// Without the order a pilot who
// gave up came back behind every newcomer: at Atlanta one asked for taxi for
// over fourteen minutes from the middle of an apron. A pilot who has given up
// and not come back yet holds nobody up. Called with p.mu held.
func (p *Pilots) inTurn(flightID string, channel contract.FrequencyHz, site frequency.Site, airborne bool) bool {
	mine, found := p.minds[flightID]
	if !found {
		return true
	}
	for id, other := range p.minds {
		if id == flightID || other.due.IsZero() || other.waiting.IsZero() || other.wanted.IsZero() ||
			other.action.Kind != Press || other.action.Readback || other.mind.Tuned != channel ||
			!other.from.Reaches(site, channel) {
			continue
		}
		if other.airborne != airborne {
			if other.airborne {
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
