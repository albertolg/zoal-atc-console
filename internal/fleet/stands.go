package fleet

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// standFor is the stand a departure is boarded at: free on the ground, and
// held for it in the shared stand authority before it is boarded there.
//
// Ground holds a stand for an arrival from the moment it names it until the
// aircraft is parked, and the arrival is not on the stand until it gets
// there. Into Toronto on 2 December Ground sent ACA763 to Gate A3 at 12:21,
// the fleet boarded JZA780 at Gate A3 at 12:32 because nothing stood on it,
// and the two met nose to nose in the lane (#1325, G87). A stand somebody
// holds is passed over, and counts as taken for the wingtips of its
// neighbours, because an aircraft is about to park there. An authority that
// cannot be reached is not a gate somebody else has: the departure is boarded,
// as Ground sends an arrival.
func (s *spawner) standFor(ctx context.Context, stands []navdata.Stand, taken map[string]bool, parked []parkedAircraft,
	need standNeed, f timetable.Flight, flightID string, until time.Time) *navdata.Stand {
	if s.standHolds == nil {
		return freeStand(stands, taken, parked, need, fmt.Sprint(f.ID))
	}
	excluded := make(map[string]bool, len(taken))
	maps.Copy(excluded, taken)
	for range standTries {
		stand := freeStand(stands, excluded, parked, need, fmt.Sprint(f.ID))
		if stand == nil {
			return nil
		}
		held, mine, err := s.standHolds.Hold(ctx, contract.StandHold{
			Facility: f.Origin, Stand: stand.Name, FlightID: flightID, Until: until,
		})
		if err != nil {
			s.log.Warn("departure stand not held", "flight_id", flightID, "airport", f.Origin, "stand", stand.Name, "error", err)
			return stand
		}
		if mine {
			return stand
		}
		s.log.Debug("departure stand held for another flight", "flight_id", flightID, "airport", f.Origin,
			"stand", stand.Name, "held_for", held.FlightID)
		excluded[stand.Name] = true
	}
	return nil
}

// releaseStand gives a departure's stand back to the authority.
func (s *spawner) releaseStand(ctx context.Context, airport, stand, flightID string) {
	if s.standHolds == nil {
		return
	}
	if err := s.standHolds.Release(context.WithoutCancel(ctx), airport, stand, flightID); err != nil {
		s.log.Warn("departure stand not given back", "flight_id", flightID, "airport", airport, "stand", stand, "error", err)
	}
}

// standTries is how many stands a departure is offered before it waits for
// the next tick: each refused one is held for somebody else.
const standTries = 8

// standHeldAfterOffBlock is how long past its off-block time a departure
// keeps its stand in the authority: a clearance or a pushback held for
// traffic leaves it there a while yet. Past that, surveillance sees it on
// the stand for as long as it stands, and Ground sends nobody to an
// occupied stand.
const standHeldAfterOffBlock = 15 * time.Minute

// standHeldUntil is how long a departure boarded now, taking off in until,
// holds its stand.
func standHeldUntil(now time.Time, until time.Duration) time.Time {
	return now.Add(max(until-taxiOut, 0) + standHeldAfterOffBlock)
}

// standNeed is what a type needs of a stand: its code letter, its span, and
// the kind of aircraft a stand's classes call it.
func (s *spawner) standNeed(ctx context.Context, icaoType string) standNeed {
	need := standNeed{spanM: defaultSpanM}
	if s.sizes == nil {
		return need
	}
	if size, known := s.sizes.AircraftSize(ctx, icaoType); known {
		need.letter = size.CodeLetter()
		if size.WingspanFt > 0 {
			need.spanM = size.WingspanFt * 0.3048
		}
		switch size.Engine {
		case "jet":
			need.class = "jets"
		case "turboprop":
			need.class = "turboprops"
		case "piston":
			need.class = "props"
		}
	}
	return need
}

// parked is every aircraft on the ground at a field, as wide as it is: the
// ones this console flies, and the real pilots there. A stand is free only of
// all of them, not only of the stands this spawner gave out, because an
// arrival Ground parked and a real pilot at a gate are on stands too.
func (s *spawner) parked(ctx context.Context, airport *navdata.Airport) []parkedAircraft {
	field := motion.At(airport.LatitudeDeg, airport.LongitudeDeg)
	near := func(at motion.Point) bool { return motion.DistanceNM(field, at) <= fieldReachNM }
	var out []parkedAircraft
	for _, a := range s.fleet.onGround() {
		if !near(a.at) {
			continue
		}
		a.spanM = s.standNeed(ctx, a.icaoType).spanM
		out = append(out, a)
	}
	if records, err := s.flights.List(ctx); err == nil {
		for _, record := range records {
			o := record.Ownship
			// Another console's aircraft stand here too; this console's own
			// are counted above, where they are now rather than two seconds
			// ago.
			if !record.Connected || !o.OnGround || (flight.Simulated(record.ID) && s.fleet.has(record.ID)) {
				continue
			}
			if at := motion.At(o.LatitudeDeg, o.LongitudeDeg); near(at) {
				out = append(out, parkedAircraft{at: at, spanM: s.standNeed(ctx, record.AircraftType).spanM})
			}
		}
	}
	return out
}

// fieldReachNM is how far from an airport's reference point an aircraft on
// the ground is still at that airport.
const fieldReachNM = 5.0

// atStand is an aircraft parked at a field's stand, and the telemetry it
// reports beside its motion: its radio on the first position a departure
// calls there (Delivery, else Ground, else Tower) and the field.
func atStand(ctx context.Context, data published, icao, standName, icaoType string,
	occupied func(motion.Point) bool) (*motion.Flight, wire.TelemetrySnapshot, error) {
	airport, found, err := data.dataset.Airport(ctx, icao)
	if err != nil {
		return nil, wire.TelemetrySnapshot{}, err
	}
	if !found {
		return nil, wire.TelemetrySnapshot{}, fmt.Errorf("%s is not in the navdata", icao)
	}
	stand, ok := chooseStand(airport.Stands, standName, occupied)
	if !ok {
		return nil, wire.TelemetrySnapshot{}, fmt.Errorf("%s publishes no stand %q", icao, standName)
	}
	stations, err := data.directory.At(ctx, icao)
	if err != nil {
		return nil, wire.TelemetrySnapshot{}, err
	}
	tuned := firstOf(stations, contract.RoleDelivery, contract.RoleGround, contract.RoleTower)
	if tuned == 0 {
		return nil, wire.TelemetrySnapshot{}, fmt.Errorf("%s publishes no delivery, ground or tower frequency", icao)
	}
	snapshot := wire.TelemetrySnapshot{
		LatitudeDeg: stand.LatitudeDeg, LongitudeDeg: stand.LongitudeDeg,
		AltitudeFtMSL: airport.ElevationFt, HeadingTrueDeg: stand.HeadingDeg, OnGround: true,
		COM1FreqMHz: float64(tuned) / 1e6, ActiveCOM: 1, AirportID: airport.ICAO, AirportName: airport.Name,
		TransponderCode: 1200,
	}
	parked := motion.Parked(motion.At(stand.LatitudeDeg, stand.LongitudeDeg), stand.HeadingDeg, airport.ElevationFt,
		motion.PerformanceOf(icaoType))
	return parked, snapshot, nil
}
