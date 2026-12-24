package fleet

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// timetableFlightID is the flight ID of one day's flying of a timetable
// flight: the same on every console and after every restart, so two consoles
// claim one name rather than fly two aircraft. The day is the UTC date it
// takes off, which is takeoffIn from now: ahead for a departure, behind for a
// flight already in the air. It was the spawn time until #1079, and a
// restarted console flew the whole bubble again beside the aircraft the last
// one had left holding their taxi routes.
func timetableFlightID(f timetable.Flight, now time.Time, takeoffIn time.Duration) string {
	return fmt.Sprintf("%stt:%d:%s", aipilot.IDPrefix, f.ID, now.Add(takeoffIn).UTC().Format("20060102"))
}

// timetableOf is the timetable flight a flight ID names, false for one that
// names none: an operator's aircraft, or a real pilot.
func timetableOf(flightID string) (int64, bool) {
	rest, ok := strings.CutPrefix(flightID, aipilot.IDPrefix+"tt:")
	if !ok {
		return 0, false
	}
	number, _, _ := strings.Cut(rest, ":")
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// givesBackFlown is whether a flight that ended for this reason may be flown
// again: its console stopped or died, which is nothing the flight did. One
// that left the bubble, parked or was taken off by an operator is flown.
func givesBackFlown(reason string) bool {
	return reason == aipilot.ReasonConsoleStopping || reason == aipilot.ReasonAbandoned
}

// elsewhere is whether another console was flying the timetable flight a
// moment ago.
func (s *spawner) elsewhere(id int64, now time.Time) bool {
	at, found := s.refused[id]
	if found && now.Sub(at) >= refusedFor {
		delete(s.refused, id)
		return false
	}
	return found
}

// claim takes one day's flight for this console, and reports whether it is
// this console's to fly.
func (s *spawner) claim(ctx context.Context, f timetable.Flight, flightID string, now time.Time) bool {
	if s.claims == nil {
		return true
	}
	won, err := s.claims.Claim(ctx, flightID, s.console)
	if err != nil {
		s.log.Warn("traffic flight not claimed", "flight_id", flightID, "error", err)
		return false
	}
	if !won {
		s.refused[f.ID] = now
	}
	return won
}

func (s *spawner) unclaim(ctx context.Context, flightID string) {
	if s.claims == nil {
		return
	}
	if err := s.claims.Unclaim(context.WithoutCancel(ctx), flightID); err != nil {
		s.log.Warn("traffic flight not given back", "flight_id", flightID, "error", err)
	}
}
