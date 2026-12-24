package fleet

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Arrivals come at the rate a runway can land them.
//
// A flight caught aloft inside the bubble was flown wherever the timetable had
// it. Into Washington on 13 December five arrivals for National were put in the
// air inside a second, on every side of the field. The day they were recorded
// on, a center and an approach control had been spacing
// them for an hour; here they arrived at Approach unspaced, all at once, and
// its channel never recovered (Approach A86).
//
// So an arrival is put in the air only behind a gap: arrivalGapNM to go from
// every other arrival to its runway, real pilots included. The ones left out
// are asked about again, and join when there is room.

const (
	// arrivalGapNM is the spacing two arrivals to one runway are started with,
	// by the distance each has to go. Five miles is two minutes at approach
	// speed: thirty an hour, what one runway lands with departures between, and
	// two more than radar separation needs, for an approach to spend.
	arrivalGapNM = 5.0
	// meteredNM is how near its destination a flight is an arrival to be
	// spaced. Further out there is the time to space it.
	meteredNM = 60.0
	// waitFor is how long a flight left out waits to be asked about again.
	waitFor = 15 * time.Second
)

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
		if math.Abs(other.ToGoNM-next.ToGoNM) < arrivalGapNM {
			return false
		}
	}
	return true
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
	return out
}

// landingRunway is the runway a flight this console flies filed to land on.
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
	if s.landing == nil {
		s.landing = map[string]string{}
	}
	s.landing[flightID] = plan.ArrivalRunway
	return plan.ArrivalRunway
}

// arrivalOf is a flight as an arrival, where it is near enough its destination
// to be one.
func (s *spawner) arrivalOf(ctx context.Context, f timetable.Flight, at motion.Point) (arrival, bool) {
	point := s.airportPoint(ctx, f.Destination)
	if point == nil {
		return arrival{}, false
	}
	toGo := motion.DistanceNM(at, *point)
	return arrival{Field: strings.ToUpper(strings.TrimSpace(f.Destination)), Runway: f.ArrivalRunway, ToGoNM: toGo}, toGo <= meteredNM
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

// wait leaves a flight out for now.
func (s *spawner) wait(f timetable.Flight, now time.Time, why string, channel contract.FrequencyHz) {
	if s.waiting == nil {
		s.waiting = map[int64]time.Time{}
	}
	s.waiting[f.ID] = now.Add(waitFor)
	s.log.Debug("traffic flight left out", "callsign", f.Callsign, "destination", f.Destination,
		"runway", f.ArrivalRunway, "frequency_hz", channel, "reason", why)
}
