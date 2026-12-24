package aipilot

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// GiveUpAfter is how long a call waits for a quiet channel before the pilot
// stops listening for a gap and tries again later (Backoff). A readback never
// gives up: the controller is waiting for it.
//
// It used to let the call go until the menu next changed. A position's menu
// for an aircraft that has not called never changes, so under a bank of sixty
// at Toronto fifty-four pilots gave up once and never called again.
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
	for _, w := range ready {
		channel := p.cockpit.Tuned(w.flightID)
		site := p.site(ctx, w.flightID)
		audible := p.cfg.Audible == nil || p.cfg.Audible(ctx, w.flightID, channel, now)
		// The window kept for this aircraft's own readback is not a reason
		// for it to wait (#1143). Nor, for a readback, is an instruction to a
		// real pilot waiting for the channel: the answer to the last
		// instruction comes before the next one, as on any frequency (#1211).
		// Every other call waits behind that instruction.
		quiet, err := now, error(nil)
		if audible {
			except := []string{frequency.ReadbackHolder(w.flightID)}
			if w.action.Readback {
				except = append(except, frequency.AnyNextUp)
			}
			quiet, err = p.cfg.Occupancy.QuietFrom(ctx, channel, site, now, except...)
		}
		if err != nil {
			// A record that cannot be read costs the courtesy, never the call.
			p.log.Debug("ai pilot could not read the channel", "flight_id", w.flightID, "error", err)
			quiet = now
		}
		if audible && !quiet.After(now) && !p.heard(ctx, channel, site) {
			// Quiet by every voice's claim, and still playing somewhere.
			quiet = now.Add(lookAgain)
		}
		p.mu.Lock()
		m, found := p.minds[w.flightID]
		if !found || m.action.identity() != w.action.identity() || m.due.IsZero() {
			p.mu.Unlock()
			continue
		}
		if quiet.After(now) {
			if m.waiting.IsZero() {
				m.waiting = now
			}
			if !w.action.Readback && now.Sub(m.waiting) >= GiveUpAfter {
				retry := Backoff(w.flightID + ":" + w.action.Item.Key + ":" + m.waiting.String())
				m.due, m.waiting = now.Add(retry), time.Time{}
				p.log.Info("ai pilot gave up on a busy channel", "flight_id", w.flightID,
					"key", w.action.Item.Key, "retry_in", retry)
			} else {
				// Back when it falls quiet, and never later than a look a
				// second from now: a claim can end early (a released
				// push-to-talk), and a long one must still be given up on.
				m.due = quiet.Add(Spread(w.flightID + ":" + w.action.Item.Key + ":" + quiet.String()))
				if look := now.Add(lookAgain); m.due.After(look) {
					m.due = look
				}
			}
			p.mu.Unlock()
			continue
		}
		m.mind, m.due, m.waiting = m.mind.Pressing(w.action), time.Time{}, time.Time{}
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
		// Keyed up: the window kept for it is used (#1143).
		if err := p.cfg.Occupancy.Release(ctx, channel, frequency.ReadbackHolder(w.flightID)); err != nil {
			p.log.Debug("ai pilot could not end its readback window", "flight_id", w.flightID, "error", err)
		}
		out = append(out, w)
	}
	return out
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

// heard is whether everything said on a channel in range of site has played in every cockpit
// that can still hear it. A record that cannot be read costs the courtesy,
// never the call.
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
