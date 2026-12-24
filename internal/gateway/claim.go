package gateway

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"
)

// heldFlight is one flight this instance owns, and the way to give it up. A
// console that loses a lease must stop speaking on that socket immediately, so
// the heartbeat needs to be able to close a connection it is not reading.
type heldFlight struct {
	lease          Lease
	installationID string
	// heard is when the connection last read a frame, in Unix nanoseconds of
	// this process's clock.
	heard *atomic.Int64
	close func(reason string)
	// drop closes the socket without the closing handshake. It is for a
	// connection already known to be dead, which would never answer one.
	drop func()
}

// claim derives a flight identity from what the shipped protocol carries, and
// takes exclusive ownership of it.
//
// This derivation is migration-time scaffolding, and the design records why: the
// shipped protocol identifies an installation, not a flight, so nothing here can
// tell one flight from the next one out of the same X-Plane directory. An
// explicit flight-session identity needs an additive protocol revision.
func (s *Server) claim(ctx context.Context, installationID, connectionID string, arrived time.Time) (Lease, error) {
	if installationID == "" {
		// It sent no hello, so it has no identity to be the same flight as
		// anybody else. Two of those are two flights, never one shared cockpit.
		return s.own.Claim(ctx, "anon:"+connectionID)
	}

	lease, err := s.own.Claim(ctx, installationID)
	if !errors.Is(err, ErrFlightOwned) {
		return lease, err
	}

	// The client redials the moment its socket fails, and the console can be
	// the last to find out: behind the load balancer a connection whose far
	// end has gone stays open, and nothing is read from it to say so. On
	// 8 November AC127 reconnected eight seconds after Toronto Tower cleared
	// it to land, while the old socket still held the flight; the reconnect
	// became a second flight carrying an older session's callsign, its Tower
	// had cleared nobody, and every readback of the landing clearance was
	// answered "Air Canada twenty-one, say again" for two minutes.
	if lease, ok, err := s.reclaim(ctx, installationID, arrived); ok || err != nil {
		return lease, err
	}
	// The holder may have gone while this one waited: then the flight is free,
	// and it is this aircraft's.
	if lease, err := s.own.Claim(ctx, installationID); !errors.Is(err, ErrFlightOwned) {
		return lease, err
	}

	// Two live connections may legitimately share an installation ID: it names
	// an installation, and two sims launched from one X-Plane directory share a
	// configuration file. They are two flights, so the second gets a key of its
	// own rather than displacing the first. Merging them would put two pilots'
	// transmissions on one flight.
	for n := 2; n < 32; n++ {
		candidate := installationID + "#" + strconv.Itoa(n)
		lease, err = s.own.Claim(ctx, candidate)
		if err == nil {
			s.log.Info("duplicate installation id kept apart",
				"installation_id", installationID, "flight_id", candidate)
			return lease, nil
		}
		if !errors.Is(err, ErrFlightOwned) {
			return Lease{}, err
		}
	}
	return Lease{}, fmt.Errorf("gateway: installation %q has too many live connections", installationID)
}

// reclaim hands a reconnecting aircraft back the flight its dead socket holds.
//
// Two live connections may share an installation, so holding the flight does
// not make the holder dead. Silence does: a connection that has read nothing
// for ReconnectQuiet is not a sim reporting at 1Hz or faster. One that keeps
// being heard is kept, and the arrival becomes a flight of its own as before.
//
// Silence is how long the holder has actually been quiet, asked again until it
// is decided, and not whether it was heard after the arrival. Into Sydney on
// 10 November the aircraft dialled twice when its socket died. The first redial
// took the flight back. It flushed twelve queued telemetry frames and was
// never written to again. The second redial was the client's real socket, and
// when its own wait ended it found the holder heard half a second earlier, the
// queue flush. That read as a second sim and made the pilot "#2": a flight
// with no callsign and no history. Ground cleared it to a departure runway.
// A holder heard once and then silent for ReconnectQuiet is a socket the
// aircraft left, however recently it said something. One heard throughout
// the window is a sim that is flying.
//
// Of several silent holders, the one heard last is taken: it is the socket the
// client has just lost. The oldest is a socket it left long ago, and choosing
// it put the pilot back on "#2" at 18:48:44 after sixty-nine seconds of
// silence there.
//
// Only connections this instance holds can be heard. One another console holds
// is judged by what that console last wrote down (Handover), where it has.
func (s *Server) reclaim(ctx context.Context, installationID string, arrived time.Time) (Lease, bool, error) {
	holders := func() (heldFlight, bool, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var (
			latest  heldFlight
			found   bool
			anyHeld bool
		)
		quietSince := time.Now().Add(-s.cfg.ReconnectQuiet).UnixNano()
		for _, held := range s.held {
			if held.installationID != installationID || held.heard == nil {
				continue
			}
			anyHeld = true
			heard := held.heard.Load()
			if heard > quietSince {
				continue
			}
			if !found || heard > latest.heard.Load() {
				latest, found = held, true
			}
		}
		return latest, found, anyHeld
	}
	pause := func(until time.Time) error {
		wait := time.NewTimer(time.Until(until))
		defer wait.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait.C:
			return nil
		}
	}

	if err := pause(arrived.Add(s.cfg.ReconnectQuiet)); err != nil {
		return Lease{}, false, err
	}
	decided := arrived.Add(s.decisionWindow())
	for {
		target, found, anyHeld := holders()
		if !found {
			// Between one connection letting the flight go and the next
			// recording that it holds it, nobody is listed. The flight may be
			// free: then it is this aircraft's.
			if !anyHeld {
				lease, err := s.own.Claim(ctx, installationID)
				if !errors.Is(err, ErrFlightOwned) {
					return lease, err == nil, err
				}
				if lease, taken, err := s.supersede(ctx, installationID); taken || err != nil {
					return lease, taken, err
				}
			}
			if !time.Now().Before(decided) {
				return Lease{}, false, nil
			}
			if err := pause(time.Now().Add(s.cfg.ReconnectQuiet / 10)); err != nil {
				return Lease{}, false, err
			}
			continue
		}
		lease, taken, err := s.takeOver(ctx, installationID, target)
		if taken || err != nil {
			return lease, taken, err
		}
		// Somebody else took it first: another redial from the same aircraft.
		// Whether that one is the socket still talking is the same question,
		// asked of it, and it gets the same windows to answer it in.
		decided = time.Now().Add(s.decisionWindow())
	}
}

// supersede takes a flight from a holder on another console whose aircraft has
// been quiet for longer than a live one is between two of that console's
// renewals. It reports false where there is no such holder, or nothing to
// judge one by.
func (s *Server) supersede(ctx context.Context, flightID string) (Lease, bool, error) {
	if s.cfg.Handover == nil {
		return Lease{}, false, nil
	}
	heard, known, err := s.cfg.Handover.LastHeard(ctx, flightID)
	if err != nil || !known || heard.Lease.Console == s.cfg.Console {
		return Lease{}, false, err
	}
	silent := time.Since(heard.At)
	if silent < s.supersedeAfter() {
		return Lease{}, false, nil
	}
	lease, err := s.cfg.Handover.Supersede(ctx, heard.Lease)
	if errors.Is(err, ErrFlightOwned) {
		return Lease{}, false, nil
	}
	if err != nil {
		return Lease{}, false, err
	}
	s.log.Info("reconnect takes over a silent connection on another console", "flight_id", flightID,
		"holder", heard.Lease.Console, "holder_epoch", heard.Lease.Epoch, "epoch", lease.Epoch,
		"silent_ms", silent.Milliseconds())
	return lease, true, nil
}

// takeOver drops a silent holder and claims its flight. It reports false when
// another connection claims the flight first.
func (s *Server) takeOver(ctx context.Context, installationID string, target heldFlight) (Lease, bool, error) {
	s.log.Info("reconnect takes over a silent connection", "flight_id", target.lease.FlightID,
		"installation_id", installationID, "epoch", target.lease.Epoch,
		"silent_ms", time.Since(time.Unix(0, target.heard.Load())).Milliseconds())
	target.drop()

	// The displaced connection gives the lease up as it unwinds, after it has
	// published its disconnection, so the flight is connected again only after
	// it was seen to go.
	give := time.NewTimer(reclaimRelease)
	defer give.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		lease, err := s.own.Claim(ctx, target.lease.FlightID)
		if err == nil {
			return lease, true, nil
		}
		if !errors.Is(err, ErrFlightOwned) {
			return Lease{}, false, err
		}
		s.mu.Lock()
		now, held := s.held[target.lease.FlightID]
		s.mu.Unlock()
		if held && now.lease.Epoch != target.lease.Epoch {
			return Lease{}, false, nil
		}
		select {
		case <-ctx.Done():
			return Lease{}, false, ctx.Err()
		case <-give.C:
			return Lease{}, false, nil
		case <-poll.C:
		}
	}
}

// reclaimWindows is how many quiet windows after an arrival a holder has to
// show it is silent before the arrival is taken to be a second sim. A holder
// that said something just before the first window closed gets the rest.
const reclaimWindows = 3

// decisionWindow is how long an arrival keeps asking whether its flight's
// holder has gone quiet before it becomes a flight of its own.
//
// A holder on another console is judged by what that console wrote down,
// and it may be superseded only once it has been quiet for a quiet window
// and a renewal (supersede). The window has to outlast that, or a reconnect
// gives up on a socket that is dead but not yet provably so and becomes
// "#2": with renewals more than two quiet windows apart, every reconnect to
// another console did.
func (s *Server) decisionWindow() time.Duration {
	return max(reclaimWindows*s.cfg.ReconnectQuiet, s.supersedeAfter()+s.cfg.ReconnectQuiet)
}

// supersedeAfter is how long a holder on another console must have been
// quiet before a reconnect takes its flight: longer than a live aircraft is
// ever quiet, plus the renewal its console may not have written down yet.
func (s *Server) supersedeAfter() time.Duration {
	return s.cfg.ReconnectQuiet + s.cfg.LeaseRenew
}
