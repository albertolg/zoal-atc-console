package fleet

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// reconnectGrace is how long a real pilot who disconnected is still counted,
// where they last were and on the channel they were last listening to. A
// rollout closes every socket and clients redial within seconds; without the
// grace a spawner tick in between would let all the traffic around them go.
const reconnectGrace = time.Minute

// here is whether a real pilot is connected, or left so recently that they may
// be on their way back. It reads the flight's record rather than anything in
// this process, because after a rollout another console may be flying the
// fleet.
func here(record flight.Record, now time.Time) bool {
	return record.Connected ||
		!record.DisconnectedAt.IsZero() && now.Sub(record.DisconnectedAt) < reconnectGrace
}

// silentGrace is how long a connected cockpit may send no report and still have
// traffic flown around it. A simulator paused or a client stalled keeps its
// socket and reports nothing, and the fleet is one budget between every pilot:
// on 30 December 2026 a cockpit ten miles from Los Angeles that had been silent
// for ten minutes held all of it, and a pilot at Miami had no traffic at all. It
// is long enough for a pause to look something up. The traffic comes back when
// the reports do.
const silentGrace = 3 * time.Minute

// silent is a cockpit still connected whose reports stopped longer ago than
// silentGrace. It is still where it was, and a taxiing aircraft still stops
// behind it; it holds no part of the sky.
func silent(record flight.Record, now time.Time) bool {
	return record.Connected && !record.ObservedAt.IsZero() && now.Sub(record.ObservedAt) >= silentGrace
}

// pilotsNow is where the bubble is: every real pilot here and reporting, with
// the channel they are listening on, and, from the top of a pilot's descent, the field
// they filed to, which listens to nothing.
func (s *spawner) pilotsNow(ctx context.Context, now time.Time) ([]realPilot, error) {
	records, err := s.flights.Pilots(ctx)
	if err != nil {
		return nil, err
	}
	var out []realPilot
	seen := map[string]bool{}
	for _, record := range records {
		if flight.Simulated(record.ID) || !here(record, now) || silent(record, now) {
			continue
		}
		o := record.Ownship
		if o.LatitudeDeg == 0 && o.LongitudeDeg == 0 {
			continue
		}
		seen[record.ID] = true
		out = append(out, realPilot{Position: motion.At(o.LatitudeDeg, o.LongitudeDeg), Channel: record.ActiveFrequencyHz, Flight: record.ID})
		if field, ok := s.destinationAhead(ctx, record); ok {
			out = append(out, realPilot{Position: field, Flight: record.ID, Arriving: &arrival{
				Field: s.descending[record.ID], ToGoNM: motion.DistanceNM(o.Position(), field)}})
		}
	}
	for flightID := range s.descending {
		if !seen[flightID] {
			delete(s.descending, flightID)
		}
	}
	return out, nil
}

// destinationAhead is the field a real pilot filed to, once they are past the
// top of their descent to it and until they are on the ground. It is a second
// centre for the bubble, so the destination has aircraft at its stands and in
// its sky before the pilot arrives.
func (s *spawner) destinationAhead(ctx context.Context, record flight.Record) (motion.Point, bool) {
	if s.plans == nil || s.data.dataset == nil {
		return motion.Point{}, false
	}
	if record.Ownship.OnGround {
		delete(s.descending, record.ID)
		return motion.Point{}, false
	}
	plan, found, err := s.plans.Get(ctx, record.ID)
	if err != nil || !found {
		return motion.Point{}, false
	}
	destination := strings.ToUpper(strings.TrimSpace(plan.Destination))
	if destination == "" {
		return motion.Point{}, false
	}
	field, found, err := s.data.dataset.Airport(ctx, destination)
	if err != nil || !found {
		return motion.Point{}, false
	}
	at := motion.At(field.LatitudeDeg, field.LongitudeDeg)
	if s.descending[record.ID] != destination {
		if !pastTopOfDescent(record.Ownship, at, field.ElevationFt) {
			return motion.Point{}, false
		}
		if s.descending == nil {
			s.descending = map[string]string{}
		}
		s.descending[record.ID] = destination
		s.log.Info("traffic started at a destination: its pilot is past the top of descent",
			"flight_id", record.ID, "destination", destination,
			"distance_nm", int(motion.DistanceNM(record.Ownship.Position(), at)), "altitude_ft", int(record.Ownship.AltitudeFtMSL))
	}
	return at, true
}

// pastTopOfDescent is an aircraft in the air close enough to a field to be
// descending to it: within three miles for every thousand feet it has to
// lose, and ten more to slow down.
func pastTopOfDescent(ownship contract.AircraftState, field motion.Point, fieldElevationFt float64) bool {
	if ownship.OnGround {
		return false
	}
	toLose := max(ownship.AltitudeFtMSL-fieldElevationFt, 0)
	return motion.DistanceNM(ownship.Position(), field) <= toLose/1000*descentNMPerThousandFt+decelerationNM
}

// descentNMPerThousandFt and decelerationNM are the planning rule a pilot
// uses for the top of descent: three to one, and ten miles to slow down.
const (
	descentNMPerThousandFt = 3.0
	decelerationNM         = 10.0
)

// pilotsOnGroundEvery is how often the fleet looks where the real pilots on
// the ground are. A pilot taxiing at fifteen knots covers eight metres in that
// time, a small part of the distance a taxi stops behind another.
const pilotsOnGroundEvery = time.Second

// watchPilots shows the fleet's taxis where the real pilots on the ground are,
// every pilotsOnGroundEvery, until the context ends. A console not flying the
// fleet reads nothing. A failed read leaves the last positions standing.
func watchPilots(flights *flight.Flights, fleet *sky) func(context.Context) error {
	look := lookForPilots(flights)
	return func(ctx context.Context) error {
		ticker := time.NewTicker(pilotsOnGroundEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				if fleet.alone() {
					continue
				}
				if pilots, err := look(ctx); err == nil {
					fleet.seePilots(pilots)
				}
			}
		}
	}
}

// lookForPilots reads where the real pilots on the ground are now.
func lookForPilots(flights *flight.Flights) func(context.Context) ([]motion.Neighbour, error) {
	return func(ctx context.Context) ([]motion.Neighbour, error) {
		records, err := flights.Pilots(ctx)
		if err != nil {
			return nil, err
		}
		return pilotsOnGround(records, time.Now()), nil
	}
}

// pilotsOnGround is every real pilot here and on the ground, as the fleet's
// taxis see them.
func pilotsOnGround(records []flight.Record, now time.Time) []motion.Neighbour {
	var out []motion.Neighbour
	for _, record := range records {
		o := record.Ownship
		if flight.Simulated(record.ID) || !here(record, now) || !o.OnGround || o.LatitudeDeg == 0 && o.LongitudeDeg == 0 {
			continue
		}
		out = append(out, motion.Neighbour{FlightID: record.ID, Piloted: true, State: motion.State{
			Position: motion.At(o.LatitudeDeg, o.LongitudeDeg), AltitudeFt: o.AltitudeFtMSL,
			HeadingDeg: o.HeadingDeg, GroundspeedKts: o.GroundspeedKts, OnGround: true,
		}})
	}
	return out
}
