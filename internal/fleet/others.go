package fleet

import (
	"context"
	"hash/fnv"
	"maps"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// What the other consoles fly, as this one's spawner has to know it where the fleet is
// shared (sharing.go). Almost all that ties aircraft together is at one field or around
// one group, and one console flies all of that. What is left is here.

// callsignFlown is whether an aircraft is flying under a callsign, whoever flies it.
func (s *spawner) callsignFlown(callsign string) bool {
	return s.fleet.flying(callsign) || slices.ContainsFunc(s.others, func(other whereabouts) bool {
		return callsign != "" && !other.Resting && other.Callsign == callsign
	})
}

// countOthers adds to the traffic aloft what the other consoles fly of it: arrivals to
// any field, and aircraft on a channel somebody near hears.
func (s *spawner) countOthers(ctx context.Context, pilots []realPilot, with *aloft) {
	flown := map[string]bool{}
	for _, id := range s.fleet.IDs() {
		flown[id] = true
	}
	for _, other := range s.others {
		flown[other.FlightID] = true
	}
	maps.DeleteFunc(s.landing, func(flightID, _ string) bool { return !flown[flightID] })
	points := pilotPoints(pilots)
	for _, other := range s.others {
		if other.Tuned != 0 {
			if miles, found := nearestPilotNM(points, other.At); found && miles <= nearbyNM {
				with.onChannel[other.Tuned]++
			}
		}
		if other.Bound == "" {
			continue
		}
		field := s.airportPoint(ctx, other.Bound)
		if field == nil {
			continue
		}
		if toGo := motion.DistanceNM(other.At, *field); toGo <= meteredNM {
			with.arrivals = append(with.arrivals, arrival{Field: other.Bound, Runway: s.landingRunway(ctx, other.FlightID), ToGoNM: toGo})
		}
	}
}

// expectDescents takes the field each pilot is coming down to from the consoles that
// saw them start down: one held level below the profile since would not be seen to
// (destinationAhead).
func (s *spawner) expectDescents(descending map[string]string) {
	if s.descending == nil {
		s.descending = map[string]string{}
	}
	for pilot, field := range descending {
		if _, known := s.descending[pilot]; !known {
			s.descending[pilot] = field
		}
	}
}

// addressesFrom is where a console starts counting the addresses it gives aircraft, so
// that two that start together do not give the same ones.
func addressesFrom(console string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(console))
	return h.Sum32() % (addressesEach / 2)
}

// addressesEach is how many addresses there are for the timetable's aircraft, and as
// many again for an operator's (aiModeSBase).
const addressesEach = 0x8000
