package fleet

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Coming back: a flight let go in the air has not finished its flight. A pilot
// hears it far out on a centre's channel, one of the two changes channel, and it
// goes. It is flown again when the timetable next has it inside the bubble.
//
// In kord/22 (26 December), 13 arrivals for O'Hare were caught 178 to 360 NM out
// because a pilot 60 to 80 NM from them was on their centre's channel. They were
// let go 71 to 320 NM out and never landed, since each had been flown that day.
const (
	// awayFor is how long a flight let go in the air stays away: long enough
	// for every position to have ended its session, and for one going in and
	// out at the edge of the bubble not to check in every minute.
	awayFor = 5 * time.Minute
	// comingBackKts is the fastest a flight can have flown while it was away:
	// a jet with a strong wind behind it. A timetable place further than that
	// from where it was let go is one it cannot have reached.
	comingBackKts = 600.0
)

// leftAloft is where and when a flight was let go in the air.
type leftAloft struct {
	Position motion.Point
	At       time.Time
}

// canBe is whether the flight let go there can be at a place now: it has been
// away for awayFor, it is nearer its destination than it was, and it could have
// flown that far.
func (l *leftAloft) canBe(at, destination motion.Point, now time.Time) bool {
	away := now.Sub(l.At)
	return away >= awayFor &&
		motion.DistanceNM(at, destination) < motion.DistanceNM(l.Position, destination) &&
		motion.DistanceNM(l.Position, at) <= away.Hours()*comingBackKts
}

// letGoAloft lets a flight that left in the air be flown again. It stays flown
// here, so it does not leave its origin a second time or come back only because a
// pilot hears it, until canBe.
//
// Its claim for the day becomes one that lapses after awayFor. A console that
// takes the fleet meanwhile knows nothing of where it was let go, and that claim
// is what keeps it away there.
func (s *spawner) letGoAloft(ctx context.Context, flightID string, id int64, at motion.Point, now time.Time) {
	if s.left == nil {
		s.left = map[int64]leftAloft{}
	}
	s.left[id] = leftAloft{Position: at, At: now}
	s.unclaim(ctx, flightID)
	if s.away == nil {
		return
	}
	if _, err := s.away.Claim(context.WithoutCancel(ctx), flightID, s.console); err != nil {
		s.log.Warn("traffic flight not kept away", "flight_id", flightID, "error", err)
	}
}

// comesBack is whether a flight let go in the air is flown again from the place
// the timetable has it at now.
func (s *spawner) comesBack(ctx context.Context, f timetable.Flight, at motion.Point, now time.Time) bool {
	left, found := s.left[f.ID]
	destination := s.airportPoint(ctx, f.Destination)
	return found && destination != nil && left.canBe(at, *destination, now)
}
