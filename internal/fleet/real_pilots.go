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
// rollout closes every socket and the client redials within seconds: at KLAX
// on 8 December the only pilot was away for six, one tick fell inside them,
// and the fleet let all 27 aircraft around them go (#1399). The traffic around
// a pilot who really left flies on for this long.
const reconnectGrace = time.Minute

// here is whether a real pilot is connected, or left so recently that they may
// be on their way back. It reads the flight's record rather than anything kept
// in this process, because the console flying the fleet after a rollout is
// not the one the pilot was on before it.
func here(record flight.Record, now time.Time) bool {
	return record.Connected ||
		!record.DisconnectedAt.IsZero() && now.Sub(record.DisconnectedAt) < reconnectGrace
}

// pilotsNow is where the bubble is: every real pilot here and the channel
// they are listening on, and the field each one filed to from the top of its
// descent (#1187), which listens to nothing.
func (s *spawner) pilotsNow(ctx context.Context, now time.Time) ([]realPilot, error) {
	records, err := s.flights.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []realPilot
	seen := map[string]bool{}
	for _, record := range records {
		if flight.Simulated(record.ID) || !here(record, now) {
			continue
		}
		o := record.Ownship
		if o.LatitudeDeg == 0 && o.LongitudeDeg == 0 {
			continue
		}
		seen[record.ID] = true
		out = append(out, realPilot{Position: motion.At(o.LatitudeDeg, o.LongitudeDeg), Channel: record.ActiveFrequencyHz})
		if field, ok := s.destinationAhead(ctx, record); ok {
			out = append(out, realPilot{Position: field, Arriving: &arrival{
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
// top of their descent to it and until they are on the ground.
//
// The bubble used to be thirty miles around the pilot alone, so a
// destination's arrivals and departures were started only as the pilot got
// there and the field was empty when they did. From the top of descent the
// destination is a second centre, its stands fill and its sky has traffic in
// it by the time the pilot joins it.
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
// the ground are. A pilot taxiing at fifteen knots covers eight metres a
// second, and a taxi of the fleet's stops eighty metres behind one.
const pilotsOnGroundEvery = time.Second

// watchPilots shows the fleet's taxis where the real pilots on the ground are,
// every pilotsOnGroundEvery, until the context ends. A console not flying the
// fleet asks nothing. A read that fails leaves the last picture standing: a
// pilot Redis did not answer about has not moved.
func watchPilots(flights *flight.Flights, fleet *sky) func(context.Context) error {
	return func(ctx context.Context) error {
		ticker := time.NewTicker(pilotsOnGroundEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case now := <-ticker.C:
				if len(fleet.IDs()) == 0 {
					fleet.seePilots(nil)
					continue
				}
				records, err := flights.List(ctx)
				if err != nil {
					continue
				}
				fleet.seePilots(pilotsOnGround(records, now))
			}
		}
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
		out = append(out, motion.Neighbour{Piloted: true, State: motion.State{
			Position: motion.At(o.LatitudeDeg, o.LongitudeDeg), AltitudeFt: o.AltitudeFtMSL,
			HeadingDeg: o.HeadingDeg, GroundspeedKts: o.GroundspeedKts, OnGround: true,
		}})
	}
	return out
}
