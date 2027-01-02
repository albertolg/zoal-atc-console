package fleet

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Arrivals are put in the air at the rate a runway can land them.
//
// A recorded flight had been spaced by the controllers before it reached this
// point, and that spacing does not match the runways and traffic here. Flown
// wherever the timetable has them, several arrivals would reach Approach at
// once and saturate its channel. So an arrival is started only with arrivalGap
// between its time to go and that of every other arrival to the runway the
// field gives it, real pilots included. One left out is asked about again after
// waitFor.
//
// One the field could as well give another runway, because it comes from neither
// side of the parallels, is put on that one where only that one has the gap, and
// files it. Miami's western arrivals are for 08L and 09 alike. In kmia/1 (27
// December) most were taken for 08L by their origins, thirteen arrivals never
// found a gap on it, and one landed on 09 in the first eighty minutes.
//
// The gap is a time because a distance shrinks on the way in: aircraft five
// miles apart at 300 knots are a minute apart, and still are on the final, where
// that is two and a half miles (#1518).

const (
	// arrivalGap is the spacing two arrivals to one runway are started with: two
	// minutes, or thirty an hour, is what one runway lands with departures
	// between. On the final it is five miles, two more than radar separation
	// needs.
	arrivalGap = 2 * time.Minute
	// meteredNM is how near its destination a flight is spaced as an arrival:
	// the last half hour or so. Nobody spaces one further out before it reaches
	// Approach, and by then there is no room left to.
	meteredNM = 200.0
	// tooLateNM is how near its field an arrival can no longer be put in the air: on
	// its final it has not called Approach, so it is cleared for nothing and nobody has
	// fitted it in. At O'Hare (kord/23, 28 December 2026) four were put there five
	// miles out at 2,000 feet. They flew over the field level, across the other finals,
	// until Approach could take them back out.
	tooLateNM = 15.0
	// waitFor is how long a flight left out waits to be asked about again.
	waitFor = 15 * time.Second
)

// inboundLegs is the speed every arrival is taken to fly at each distance to go,
// nearest first. One profile for all of them keeps the time between two the same
// all the way in. 250 knots is the limit below 10,000 feet (14 CFR 91.117).
var inboundLegs = []struct{ WithinNM, Knots float64 }{
	{15, 150}, {40, 250}, {math.Inf(1), 420},
}

// timeToGo is how long an arrival has to fly from a distance to go.
func timeToGo(toGoNM float64) time.Duration {
	hours, from := 0.0, 0.0
	for _, leg := range inboundLegs {
		if toGoNM <= from {
			break
		}
		hours += (min(toGoNM, leg.WithinNM) - from) / leg.Knots
		from = leg.WithinNM
	}
	return time.Duration(hours * float64(time.Hour))
}

// arrival is an aircraft on its way to a runway, and how far it has to go.
// Runway is empty where nobody has said which.
type arrival struct {
	Field, Runway string
	ToGoNM        float64
}

// roomToLand reports whether an arrival has its gap from every other.
func roomToLand(others []arrival, next arrival) bool {
	for _, other := range others {
		if other.Field != next.Field || (other.Runway != "" && next.Runway != "" &&
			contract.NormalizeRunway(other.Runway) != contract.NormalizeRunway(next.Runway)) {
			continue
		}
		if (timeToGo(other.ToGoNM) - timeToGo(next.ToGoNM)).Abs() < arrivalGap {
			return false
		}
	}
	return true
}

// runwayWithRoom is the runway an arrival has its gap on: the one it is given, or
// the first of the others that has it. False where none has.
func runwayWithRoom(flying []arrival, next arrival, others []string) (string, bool) {
	if roomToLand(flying, next) {
		return next.Runway, true
	}
	for _, other := range others {
		next.Runway = other
		if roomToLand(flying, next) {
			return other, true
		}
	}
	return "", false
}

// aloft is the traffic a flight about to be flown joins: the arrivals on
// their way to each field, and how many of the fleet are on each channel.
type aloft struct {
	arrivals  []arrival
	onChannel map[contract.FrequencyHz]int
}

// aloftNow is that traffic now.
func (s *spawner) aloftNow(ctx context.Context, pilots []realPilot) *aloft {
	out := &aloft{onChannel: map[contract.FrequencyHz]int{}}
	for _, p := range pilots {
		if p.Arriving != nil {
			out.arrivals = append(out.arrivals, *p.Arriving)
		}
	}
	for _, id := range s.fleet.IDs() {
		out.onChannel[s.cockpit.Tuned(id)]++
		field, at, flying := s.fleet.boundFor(id)
		if !flying {
			continue
		}
		point := s.airportPoint(ctx, field)
		if point == nil {
			continue
		}
		if toGo := motion.DistanceNM(at, *point); toGo <= meteredNM {
			out.arrivals = append(out.arrivals, arrival{Field: field, Runway: s.landingRunway(ctx, id), ToGoNM: toGo})
		}
	}
	s.countOthers(ctx, pilots, out)
	return out
}

// landingRunway is the runway a flight this console flies is to land on, asked
// once: what its plan says does not change under it, and a tick asks about the
// whole fleet. Empty where nobody can say yet.
func (s *spawner) landingRunway(ctx context.Context, flightID string) string {
	if runway, known := s.landing[flightID]; known {
		return runway
	}
	if s.plans == nil {
		return ""
	}
	plan, found, err := s.plans.Get(ctx, flightID)
	if err != nil || !found {
		return ""
	}
	runway := s.runwayToLand(ctx, timetable.Flight{ICAOType: plan.AircraftICAO, Origin: plan.Origin,
		Destination: plan.Destination, Route: plan.Route, ArrivalRunway: plan.ArrivalRunway}, flightID)
	if runway == "" {
		return ""
	}
	if s.landing == nil {
		s.landing = map[string]string{}
	}
	s.landing[flightID] = runway
	return runway
}

// runwayToLand is the runway the controllers at its destination will give a
// flight, or the one it filed where the field has none to give.
func (s *spawner) runwayToLand(ctx context.Context, f timetable.Flight, flightID string) string {
	if given := s.runwayFor(ctx, f.Destination, contract.RunwayArrival, f, flightID, geo.Point{}); given.Known {
		return given.Runway
	}
	return f.ArrivalRunway
}

// arrivalOf is a flight as an arrival, where it is near enough its destination
// to be one.
func (s *spawner) arrivalOf(ctx context.Context, f timetable.Flight, flightID string, at motion.Point) (arrival, bool) {
	point := s.airportPoint(ctx, f.Destination)
	if point == nil {
		return arrival{}, false
	}
	toGo := motion.DistanceNM(at, *point)
	if toGo > meteredNM {
		return arrival{}, false
	}
	return arrival{Field: strings.ToUpper(strings.TrimSpace(f.Destination)), Runway: s.runwayToLand(ctx, f, flightID), ToGoNM: toGo}, true
}

// waits reports a flight left out a moment ago.
func (s *spawner) waits(id int64, now time.Time) bool {
	until, waiting := s.waiting[id]
	if waiting && !now.Before(until) {
		delete(s.waiting, id)
		return false
	}
	return waiting
}

// wait leaves a flight out for now. The runway is the one it would land on, empty
// where it is not an arrival yet.
func (s *spawner) wait(f timetable.Flight, now time.Time, why, runway string, channel contract.FrequencyHz) {
	if s.waiting == nil {
		s.waiting = map[int64]time.Time{}
	}
	s.waiting[f.ID] = now.Add(waitFor)
	s.leftOut(f, why, runway, channel)
}

// saysChannelFull logs, once for each day's flight, that a full channel keeps it out
// of the hearing ring. It is asked about again every tick, so it is not logged each
// time.
func (s *spawner) saysChannelFull(f timetable.Flight, channel contract.FrequencyHz, now time.Time) {
	if said, found := s.channelFull[f.ID]; found && now.Sub(said) < timetable.Day/2 {
		return
	}
	if s.channelFull == nil {
		s.channelFull = map[int64]time.Time{}
	}
	s.channelFull[f.ID] = now
	s.leftOut(f, "channel_full", "", channel)
}

// leftOut logs why a flight is not flown now.
func (s *spawner) leftOut(f timetable.Flight, why, runway string, channel contract.FrequencyHz) {
	s.log.Debug("traffic flight left out", "callsign", f.Callsign, "destination", f.Destination,
		"runway", runway, "frequency_hz", channel, "reason", why)
}
