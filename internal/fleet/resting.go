package fleet

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Between two flights (docs/architecture/traffic.md, "Between two flights"): an
// aircraft that has flown in stays at its stand, and flies out again as the next
// flight the timetable has for it.
//
// Its flight ends as it always did, two minutes after it parked, so every
// controller lets the flight go. The aircraft is then flown under a flight ID of its
// own, resting: at the stand, with no crew, no radio and no plan, in nobody's way
// and asking for nothing. departBefore its next take-off, that one ends too and the
// next flight is boarded at the stand it is on.
//
// The next aircraft is always boarded before the last one leaves. A console killed in
// between leaves both, and the next tick lets the older one go.
const (
	// turnround is the least time between parking and going off blocks again: the
	// full servicing turn round of an A320 (Airbus, "A320 Aircraft Characteristics -
	// Airport and Maintenance Planning", figure 5-2-0-991-006-A01, July 2026). At
	// Denver nineteen in twenty of the recorded ones took longer. It is used for
	// every type, though a wide-body needs more.
	turnround = 44 * time.Minute
	// restingCap is how many aircraft rest at once, beside the fleetCap that fly. A
	// cockpit is sent the 120 aircraft nearest to it (traffic.PublisherConfig), and
	// the resting ones must not crowd out the 50 that move or other pilots.
	restingCap = 60
	// saveRestingEvery is how often a resting aircraft is saved. Nothing about it
	// changes, and the save only has to be younger than keptFor.
	saveRestingEvery = 30 * time.Second
	// standReachM is how near a stand's published place an aircraft's nose gear is
	// to be on it.
	standReachM = 20.0
)

// rest is what the spawner knows of a resting aircraft.
type rest struct {
	// Since is when it parked.
	Since time.Time `json:"since"`
	// Next is the timetable flight it flies next, zero for none from here, and
	// LeavesAt when that one is to take off.
	Next     int64     `json:"next,omitempty"`
	LeavesAt time.Time `json:"leaves_at,omitzero"`
}

// restingID is the flight ID an aircraft rests under after a timetable flight.
func restingID(flightID string) string {
	return aipilot.IDPrefix + "stand:" + strings.TrimPrefix(flightID, aipilot.IDPrefix+"tt:")
}

// working is how many aircraft fly or are about to: the ones an allowance counts.
func (s *spawner) working() int { return len(s.fleet.IDs()) - len(s.rests) }

// airframeAboard is whether the aircraft that flew f is in the fleet already, flying
// another of its flights or resting between two. It is one aircraft, so f waits for
// it.
func (s *spawner) airframeAboard(f timetable.Flight) bool {
	airframe := f.Airframe()
	if airframe == "" {
		return false
	}
	for _, other := range s.airframes {
		if other == airframe {
			return true
		}
	}
	return slices.ContainsFunc(s.others, func(other whereabouts) bool { return other.Airframe == airframe })
}

// stay leaves the aircraft of a flight that has parked at its stand, resting. It
// answers whether the flight may leave: true once the aircraft rests, and where it
// cannot, because it is not on a published stand or that stand is somebody else's.
// False asks again next tick.
func (s *spawner) stay(ctx context.Context, flightID string, at motion.Point, now time.Time) bool {
	id := restingID(flightID)
	if _, already := s.rests[id]; already {
		return true
	}
	f, found, err := s.day.Flight(ctx, s.spawned[flightID])
	if err != nil {
		s.log.Warn("parked traffic flight not read", "flight_id", flightID, "error", err)
		return false
	}
	aircraft, known := s.roster.aircraft()[flightID]
	if !found || !known {
		return true
	}
	airport, found, err := s.data.dataset.Airport(ctx, f.Destination)
	if err != nil {
		s.log.Warn("parked traffic flight's field not read", "flight_id", flightID, "error", err)
		return false
	}
	if !found {
		return true
	}
	stand, on := standAt(airport.Stands, at)
	if !on || s.stands[f.Destination][stand.Name] {
		return true
	}
	resting := rest{Since: s.stopped[flightID]}
	if resting.Next, resting.LeavesAt, err = s.nextFlight(ctx, f, now); err != nil {
		s.log.Warn("parked aircraft's next flight not read", "flight_id", flightID, "error", err)
		return false
	}
	if len(s.rests) >= restingCap {
		s.sendAway(ctx, s.restingAt("")[0], "resting_full")
	}
	aircraft.FlightID, aircraft.Unattended = id, true
	s.fleet.add(id, standingOn(stand, airport, aircraft.ICAOType), f.Destination, "", nil,
		wire.TelemetrySnapshot{TransponderCode: 1200, AirportID: airport.ICAO, AirportName: airport.Name})
	s.fleet.identify(id, aircraft.Callsign, aircraft.ICAOType, aircraft.ModeS)
	s.fleet.rest(id)
	if err := s.cockpit.Board(ctx, aircraft, s.fleet.position(id)); err != nil {
		s.fleet.remove(id)
		s.log.Warn("parked aircraft did not stay", "flight_id", flightID, "error", err)
		return false
	}
	s.adopt(id, spawnedAs{Timetable: f.ID, Stand: [2]string{f.Destination, stand.Name}, Airframe: f.Airframe(), Rest: &resting})
	s.roster.boarded(aircraft)
	s.log.Info("traffic aircraft rests at its stand", "flight_id", id, "callsign", aircraft.Callsign,
		"airport", f.Destination, "stand", stand.Name, "next", resting.Next, "leaves_at", resting.LeavesAt)
	return true
}

// nextFlight is the timetable flight an aircraft that has flown f in flies out as,
// and when that takes off: the next one of the same airframe, where it leaves from
// the field f landed at. Where the next one leaves from another field, nobody
// recorded how the aircraft got there, and it has none. Zero for none.
func (s *spawner) nextFlight(ctx context.Context, f timetable.Flight, now time.Time) (int64, time.Time, error) {
	// f landed at its time of day nearest to now, however late it was flown.
	at := s.clock(now)
	since := ((timetable.TimeOfDay(at)-f.Takeoff-f.Duration)%timetable.Day + timetable.Day) % timetable.Day
	if since > timetable.Day/2 {
		since -= timetable.Day
	}
	next, takeoff, found, err := s.day.NextFlight(ctx, f, at.Add(-since))
	if err != nil || !found || next.Origin != f.Destination || s.flown[next.ID] {
		return 0, time.Time{}, err
	}
	return next.ID, takeoff.Add(-s.shift), nil
}

// flyOn boards the next flight of every resting aircraft it is time for, at the
// stand the aircraft is on, the earliest take-off first, while the pilots it is
// near have room for it.
func (s *spawner) flyOn(ctx context.Context, now time.Time, room *allowance) {
	due := slices.SortedFunc(maps.Keys(s.rests), func(a, b string) int {
		if c := s.rests[a].LeavesAt.Compare(s.rests[b].LeavesAt); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	for _, id := range due {
		resting := s.rests[id]
		if resting.Next == 0 || resting.LeavesAt.Sub(now) > departBefore {
			continue
		}
		state, found := s.fleet.Position(id)
		if !found || !room.has(state.Position) || s.elsewhere(resting.Next, now) {
			continue
		}
		if s.boardNext(ctx, id, resting, now) {
			room.count(state.Position)
			s.sendAway(ctx, id, "flies_on")
		}
	}
}

// boardNext boards the next flight of a resting aircraft in its place, and answers
// whether it is aboard.
func (s *spawner) boardNext(ctx context.Context, id string, resting rest, now time.Time) bool {
	aircraft, known := s.roster.aircraft()[id]
	at := s.standOf[id]
	f, found, err := s.day.Flight(ctx, resting.Next)
	if !known || err != nil || !found {
		return false
	}
	flightID := timetableFlightID(f, now, resting.LeavesAt.Sub(now))
	if _, aboard := s.spawned[flightID]; aboard {
		return true
	}
	if s.callsignFlown(f.Callsign) {
		return false
	}
	airport, found, err := s.data.dataset.Airport(ctx, at[0])
	if err != nil || !found {
		return false
	}
	nose, _ := s.fleet.noseGear(id)
	stand, found := standAt(airport.Stands, nose)
	if !found {
		return false
	}
	tuned := s.firstChannel(ctx, at[0])
	if tuned == 0 {
		return false
	}
	calls, overdue := s.callAfterTurnround(at[0], resting, now)
	// The same aircraft, whatever type its next flight was recorded as.
	f.ICAOType = aircraft.ICAOType
	if !s.boardAtStand(ctx, f, flightID, airport, stand, tuned, calls, overdue, aircraft.ModeS, now) {
		return false
	}
	if s.standHolds == nil {
		return true
	}
	// It is on the stand already, so one held for somebody else changes nothing.
	if _, mine, err := s.standHolds.Hold(ctx, contract.StandHold{
		Facility: at[0], Stand: at[1], FlightID: flightID, Until: standHeldUntil(calls),
	}); err != nil || !mine {
		s.log.Debug("stand of an aircraft flying on not held", "flight_id", flightID, "airport", at[0], "stand", at[1], "error", err)
	}
	return true
}

// callAfterTurnround is when an aircraft's next flight calls for its clearance: when
// the timetable has it, or once the aircraft has been turned round, if that is later.
// One that is late calls in its turn, like any other (first_calls.go), and it answers
// whether it is.
func (s *spawner) callAfterTurnround(field string, resting rest, now time.Time) (time.Time, bool) {
	scheduled := resting.LeavesAt.Add(-taxiOut - callBefore)
	ready := resting.Since.Add(turnround - callBefore)
	if scheduled.After(now) && !scheduled.Before(ready) {
		return scheduled, false
	}
	if ready.Before(now) {
		ready = now
	}
	return s.nextOverdueCall(field, "", ready), true
}

// restingAt is the resting aircraft of a field, or of every field for "", the first
// to go first: those with no next flight, the longest parked first, then those with
// one, the last to leave first.
func (s *spawner) restingAt(field string) []string {
	var out []string
	for id := range s.rests {
		if field == "" || s.standOf[id][0] == field {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		x, y := s.rests[a], s.rests[b]
		switch {
		case (x.Next == 0) != (y.Next == 0):
			if x.Next == 0 {
				return -1
			}
			return 1
		case x.Next == 0 && !x.Since.Equal(y.Since):
			return x.Since.Compare(y.Since)
		case x.Next != 0 && !x.LeavesAt.Equal(y.LeavesAt):
			return y.LeavesAt.Compare(x.LeavesAt)
		}
		return strings.Compare(a, b)
	})
	return out
}

// sendAway takes a resting aircraft from its stand. Its next flight, if it had one,
// is a departure like any other from then on.
func (s *spawner) sendAway(ctx context.Context, id, reason string) {
	if err := s.end(ctx, id, reason); err != nil {
		s.log.Warn("resting aircraft did not leave", "flight_id", id, "error", err)
	}
	if err := s.fleet.undraw(ctx, id); err != nil {
		s.log.Debug("resting aircraft still drawn", "flight_id", id, "error", err)
	}
}

// standAt is the published stand an aircraft is on, the nearest within standReachM
// of its nose gear.
func standAt(stands []navdata.Stand, at motion.Point) (navdata.Stand, bool) {
	best, nearest := navdata.Stand{}, standReachM
	found := false
	for _, stand := range stands {
		if d := motion.DistanceNM(at, motion.At(stand.LatitudeDeg, stand.LongitudeDeg)) * motion.MetresPerNM; d <= nearest {
			best, nearest, found = stand, d, true
		}
	}
	return best, found
}

// standingOn is an aircraft parked at a stand, as the field publishes it.
func standingOn(stand navdata.Stand, airport *navdata.Airport, icaoType string) *motion.Flight {
	return motion.OnStand(motion.At(stand.LatitudeDeg, stand.LongitudeDeg), stand.HeadingDeg, airport.ElevationFt,
		motion.PerformanceOf(icaoType))
}
