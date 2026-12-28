package fleet

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// The spawner (docs/architecture/traffic.md, "The bubble"): which of the real
// day's flights are flown, and when they stop being.
const (
	spawnEvery = 5 * time.Second
	// departBefore is how long before its take-off time a departure is put at
	// its stand. It is there twenty minutes before it calls for its clearance
	// (take-off less taxiOut less callBefore), so a pilot at the field sees
	// the stands full of the coming departures, each calling at its own time.
	departBefore = 45 * time.Minute
	// departLatest is the latest before take-off a departure still appears:
	// later and it could not make its slot.
	departLatest = 10 * time.Minute
	// taxiOut is the off-block time before take-off the timetable does not
	// record, and callBefore how long before off-block a departure calls for
	// its clearance (docs/architecture/traffic-flow.md, 2).
	taxiOut    = 15 * time.Minute
	callBefore = 10 * time.Minute
	// parkedFor is how long an arrival stands at its stand before it goes, and
	// strandedFor how long one stands anywhere else: long enough for a queue
	// to move, and not for ever where nobody taxies it in.
	parkedFor   = 2 * time.Minute
	strandedFor = 30 * time.Minute
	// refusedFor is how long a timetable flight another console claimed is
	// left alone before this one asks again: that console may stop, give it
	// back, and leave it for somebody to fly.
	refusedFor = time.Minute
	// flownFor is how long a claim to fly a day's flight lasts: past the end
	// of the longest flight, so the day's flying is claimed for all of it.
	flownFor = 36 * time.Hour
)

type spawner struct {
	day     *timetable.Timetable
	data    published
	flights *flight.Flights
	cockpit *aipilot.Cockpit
	pilots  *aipilot.Pilots
	fleet   *sky
	plans   *redisstore.FlightPlanStore
	sizes   contract.AircraftSizes
	// codes is the transponder-code pool a flight caught aloft takes its code
	// from (redis.BeaconStore). Nil derives one.
	codes contract.BeaconCodes
	// standHolds is the stand authority Ground holds a gate in for an arrival
	// (redis.StandStore). A departure is boarded only at a stand nobody holds,
	// and holds it while it stands there. Nil boards at any stand free on the
	// ground.
	standHolds contract.Stands
	// strips is the clearance board a flight caught aloft puts the clearance
	// it is flying on (redis.StripStore). Nil puts none.
	strips contract.Strips
	// field is the runway each field is using for an aircraft, the same answer
	// the controllers are given (roles.Dependencies.Field). A recorded SID or
	// STAR is flown only for the runway it was recorded on
	// (recorded_procedures.go). Nil keeps every recording.
	field contract.Configuration
	// claims is which console flies each day's flight (redis.ClaimStore);
	// console names this one. Nil claims nothing, for a console alone.
	claims  aipilot.Claims
	console string
	// away is the same claims lapsing after awayFor, which keep a flight let go
	// in the air from every console until it may be flown again
	// (left_aloft.go). Nil keeps it away on this console only.
	away aipilot.Claims
	// roster is told every aircraft boarded, so the fleet keeps it, and every
	// flight that left, after it has: what was kept of it goes.
	roster *roster
	log    *slog.Logger
	// shift moves the time of day the timetable is read at, so a load run
	// can fly the same hour whenever it is made (-timetable-at). Zero is the
	// wall clock. Only the timetable's clock moves: leases, claims and the
	// aircraft themselves run on the real one.
	shift time.Duration

	// flown is each timetable flight flown today, so one that left the bubble
	// is not flown again, except as left allows; left is where each one let go
	// in the air was (left_aloft.go); spawned maps a flight ID to its timetable
	// flight; stands are the stands taken at each field; stopped is when a
	// flown flight came to rest after its flight.
	flown   map[int64]bool
	left    map[int64]leftAloft
	spawned map[string]int64
	stands  map[string]map[string]bool
	standOf map[string][2]string
	stopped map[string]time.Time
	// refused is when another console was found flying a timetable flight.
	refused map[int64]time.Time
	issued  uint32
	// tunedAt is the channel a flight in the air outside the bubble would be
	// tuned to, worked out when it was last a candidate for the hearing ring:
	// asked again after a minute rather than every tick.
	tunedAt map[int64]tuning
	// descending is the field each real pilot past its top of descent filed
	// to, by flight ID: kept once reached, so a pilot held level below the
	// profile does not take the destination's traffic away again.
	descending map[string]string
	// landing is the runway each flight flown here is to land on, and
	// waiting when each one left out for now is asked about again
	// (metering.go).
	landing map[string]string
	waiting map[int64]time.Time
}

// tuning is the channel a timetable flight would be tuned to, and when that
// was worked out. Channel 0 is one that would not be caught.
type tuning struct {
	channel contract.FrequencyHz
	at      time.Time
}

// tunedFor is how long a tuning is used before it is worked out again.
const tunedFor = time.Minute

// reset forgets every flight: the fleet has gone to another console, which
// adopts them with what this one kept of each.
func (s *spawner) reset() {
	s.flown, s.spawned, s.stands, s.stopped = map[int64]bool{}, map[string]int64{}, map[string]map[string]bool{}, map[string]time.Time{}
	s.standOf, s.refused = map[string][2]string{}, map[int64]time.Time{}
	s.landing, s.waiting = map[string]string{}, map[int64]time.Time{}
	s.left = map[int64]leftAloft{}
}

// spawnedAs is what the spawner knows of one flight it flies, kept with the
// aircraft so the console that flies it on lets it go when this one would
// have.
type spawnedAs struct {
	Timetable int64     `json:"timetable"`
	Stand     [2]string `json:"stand,omitzero"`
	Stopped   time.Time `json:"stopped,omitzero"`
}

// record is what the spawner knows of a flight, false for one it did not
// spawn (an operator's).
func (s *spawner) record(flightID string) (spawnedAs, bool) {
	id, found := s.spawned[flightID]
	if !found {
		return spawnedAs{}, false
	}
	return spawnedAs{Timetable: id, Stand: s.standOf[flightID], Stopped: s.stopped[flightID]}, true
}

// adopt takes on a flight another console spawned.
func (s *spawner) adopt(flightID string, as spawnedAs) {
	s.flown[as.Timetable], s.spawned[flightID] = true, as.Timetable
	delete(s.left, as.Timetable)
	if as.Stand[0] != "" {
		if s.stands[as.Stand[0]] == nil {
			s.stands[as.Stand[0]] = map[string]bool{}
		}
		s.stands[as.Stand[0]][as.Stand[1]] = true
		s.standOf[flightID] = as.Stand
	}
	if !as.Stopped.IsZero() {
		s.stopped[flightID] = as.Stopped
	}
}

// forget drops a flight this console no longer flies from its own books,
// whether the flight left or another console now flies it.
func (s *spawner) forget(flightID string) {
	if at, held := s.standOf[flightID]; held {
		delete(s.stands[at[0]], at[1])
		delete(s.standOf, flightID)
	}
	delete(s.spawned, flightID)
	delete(s.stopped, flightID)
	delete(s.landing, flightID)
}

func (s *spawner) tick(ctx context.Context) error {
	now := time.Now().UTC()
	pilots, err := s.pilotsNow(ctx, now)
	if err != nil {
		return err
	}
	s.letGo(ctx, pilots, now)
	if len(pilots) == 0 {
		return nil
	}
	points := pilotPoints(pilots)
	at := s.clock(now)
	tod := timetable.TimeOfDay(at)

	// Airborne: the flights recorded on today's weekday in the air now, near
	// a pilot or on their channel within the hearing ring, at their recorded
	// position.
	cells := map[timetable.Cell]bool{}
	for _, p := range pilots {
		reach := spawnNM
		if p.Channel != 0 {
			reach = hearNM
		}
		for _, c := range timetable.CellsWithin(p.Position.LatitudeDeg, p.Position.LongitudeDeg, reach) {
			cells[c] = true
		}
	}
	list := make([]timetable.Cell, 0, len(cells))
	for c := range cells {
		list = append(list, c)
	}
	airborne, err := s.day.Airborne(ctx, at, list)
	if err != nil {
		return err
	}
	listening := pilotChannels(pilots)
	where := map[string]timetable.Point{}
	byID := map[string]timetable.Flight{}
	var candidates []candidate
	var beyond []string
	for _, f := range airborne {
		_, wasLeft := s.left[f.ID]
		if s.flown[f.ID] && !wasLeft || s.elsewhere(f.ID, now) || s.waits(f.ID, now) || s.fleet.flying(f.Callsign) {
			continue
		}
		track, err := s.day.Track(ctx, f.ID)
		if err != nil {
			continue
		}
		since := ((tod-f.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
		p, ok := track.At(since)
		if !ok || p.AltFt == nil || p.GroundspeedKts == nil || *p.AltFt < 1500 {
			// On or near the ground at either end is a departure or an
			// arrival at a field, flown from its stand or caught later.
			continue
		}
		id := fmt.Sprint(f.ID)
		where[id], byID[id] = p, f
		position := motion.At(p.LatDeg, p.LonDeg)
		if wasLeft && !s.comesBack(ctx, f, position, now) {
			continue
		}
		if insideBubble(points, position) {
			candidates = append(candidates, candidate{ID: id, Position: position})
		} else if len(listening) > 0 && !wasLeft {
			beyond = append(beyond, id)
		}
	}
	flownNow := map[string]bool{}
	for _, id := range s.fleet.IDs() {
		flownNow[id] = true
	}
	with := s.aloftNow(ctx, pilots)
	for _, c := range chooseInBubble(points, candidates, flownNow) {
		s.flyAirborne(ctx, byID[c.ID], where[c.ID], now, 0, with)
	}

	// Heard: outside the bubble, on a pilot's channel within the hearing
	// ring, as many as the channel and the fleet hold.
	var heard []heardCandidate
	for _, id := range beyond {
		f, p := byID[id], where[id]
		position := motion.At(p.LatDeg, p.LonDeg)
		near := false
		for _, pilot := range pilots {
			if pilot.Channel != 0 && motion.DistanceNM(pilot.Position, position) <= hearNM {
				near = true
				break
			}
		}
		if !near {
			continue
		}
		channel := s.tunedTo(ctx, f, p, now)
		if listening[channel] {
			heard = append(heard, heardCandidate{ID: id, Position: position, Channel: channel})
		}
	}
	if len(heard) > 0 {
		for _, c := range chooseHeard(pilots, heard, len(s.fleet.IDs()), with.onChannel) {
			s.flyAirborne(ctx, byID[c.ID], where[c.ID], now, c.Channel, with)
		}
	}

	// Departures: from a field near a pilot, at a stand, before their time.
	for _, f := range s.departures(ctx, points, at) {
		if len(s.fleet.IDs()) >= fleetCap {
			break
		}
		if s.elsewhere(f.ID, now) || s.fleet.flying(f.Callsign) {
			continue
		}
		s.flyDeparture(ctx, f, now)
	}
	return nil
}

// tunedTo is the channel a flight in the air at p would be tuned to if it were
// caught now (captureStation), worked out at most once a minute. It is asked
// before the flight is boarded, so it reads the route as recorded: boarding
// refits it to the runways in use and asks again, and a flight that then
// lands on another channel is not flown (flyAirborne).
func (s *spawner) tunedTo(ctx context.Context, f timetable.Flight, p timetable.Point, now time.Time) contract.FrequencyHz {
	if t, ok := s.tunedAt[f.ID]; ok && now.Sub(t.at) < tunedFor {
		return t.channel
	}
	if s.tunedAt == nil {
		s.tunedAt = map[int64]tuning{}
	}
	for id, t := range s.tunedAt {
		if now.Sub(t.at) >= tunedFor {
			delete(s.tunedAt, id)
		}
	}
	channel := contract.FrequencyHz(0)
	if s.data.dataset != nil && s.data.directory != nil {
		at := motion.At(p.LatDeg, p.LonDeg)
		fixes := s.route(ctx, f, at)
		toward := leg(capturePath(s.airportPoint(ctx, f.Origin), s.airportPoint(ctx, f.Destination), fixes), at, p.VerticalSpeedFPM)
		if tuned, found, err := captureStation(ctx, s.data.dataset, s.data.directory, f, at, float64(*p.AltFt), toward); err == nil && found {
			channel = tuned.Channel
		}
	}
	s.tunedAt[f.ID] = tuning{channel: channel, at: now}
	return channel
}

// departures is the flights recorded on today's weekday leaving a field near
// a pilot between departLatest and departBefore from the timetable's moment
// at.
func (s *spawner) departures(ctx context.Context, pilots []motion.Point, at time.Time) []timetable.Flight {
	summaries, err := s.data.dataset.Airports(ctx)
	if err != nil {
		return nil
	}
	var out []timetable.Flight
	for _, a := range summaries {
		if !insideBubble(pilots, motion.At(a.LatitudeDeg, a.LongitudeDeg)) {
			continue
		}
		leaving, err := s.day.Departing(ctx, a.ICAO, at.Add(departLatest), at.Add(departBefore))
		if err != nil {
			continue
		}
		for _, f := range leaving {
			if !s.flown[f.ID] {
				out = append(out, f)
			}
		}
	}
	return out
}

func (s *spawner) nextModeS() uint32 {
	s.issued++
	return aiModeSBase + 0x8000 + s.issued
}

// file is the flight plan an AI flight files: the day's, with the route the
// timetable records, which is empty for a track that passed no known fix. A
// destination alone is enough for Center to plan the descent.
//
// The route's places are resolved by the caller (route) and filed with it, so
// the plan is drawn through the same points the aircraft flies.
func (s *spawner) file(ctx context.Context, flightID string, f timetable.Flight, fixes []flightplan.Fix, now time.Time) error {
	return s.plans.Save(ctx, flightplan.Plan{
		FlightID: flightID, Callsign: f.Callsign, Origin: f.Origin, Destination: f.Destination,
		CruiseAltFt: float64(f.CruiseFt), AircraftICAO: f.ICAOType, Route: strings.TrimSpace(f.Route), Fixes: fixes,
		DepartureRunway: f.DepartureRunway, ArrivalRunway: f.ArrivalRunway,
		FiledAt: now, Source: "timetable",
	})
}

// route is a flight's filed route as places, each looked up nearest the one
// before it, starting from where the flight started: its origin, or where it
// is when navdata does not know the origin.
func (s *spawner) route(ctx context.Context, f timetable.Flight, from motion.Point) []flightplan.Fix {
	if s.data.dataset == nil {
		return nil
	}
	if origin := s.airportPoint(ctx, f.Origin); origin != nil {
		from = *origin
	}
	return filedRouteFixes(ctx, s.data.dataset, from, strings.TrimSpace(f.Route), routeEnds{
		Origin: f.Origin, Destination: f.Destination,
		DepartureRunway: f.DepartureRunway, ArrivalRunway: f.ArrivalRunway,
	})
}

// airportPoint is where an airport is, or nil where navdata does not know it.
func (s *spawner) airportPoint(ctx context.Context, icao string) *motion.Point {
	if s.data.dataset == nil {
		return nil
	}
	field, found, err := s.data.dataset.Airport(ctx, icao)
	if err != nil || !found || field == nil {
		return nil
	}
	at := motion.At(field.LatitudeDeg, field.LongitudeDeg)
	return &at
}

func (s *spawner) board(ctx context.Context, f timetable.Flight, flightID string, fl *motion.Flight, fixes []flightplan.Fix, base wire.TelemetrySnapshot, now time.Time) bool {
	if !s.claim(ctx, f, flightID, now) {
		return false
	}
	if err := s.file(ctx, flightID, f, fixes, now); err != nil {
		s.unclaim(ctx, flightID)
		s.log.Warn("traffic plan not filed", "flight", f.Callsign, "error", err)
		return false
	}
	toward := s.airportPoint(ctx, f.Destination)
	fl.Route(routePoints(fixes))
	s.fleet.add(flightID, fl, f.Origin, f.Destination, toward, base)
	aircraft := aipilot.Aircraft{FlightID: flightID, Callsign: f.Callsign, ICAOType: f.ICAOType, ModeS: s.nextModeS()}
	s.fleet.identify(flightID, aircraft.Callsign, aircraft.ICAOType, aircraft.ModeS)
	if err := s.cockpit.Board(ctx, aircraft, s.fleet.position(flightID)); err != nil {
		s.fleet.remove(flightID)
		s.unclaim(ctx, flightID)
		s.log.Warn("traffic flight not boarded", "flight", f.Callsign, "error", err)
		return false
	}
	s.flown[f.ID], s.spawned[flightID] = true, f.ID
	delete(s.left, f.ID)
	s.roster.boarded(aircraft)
	s.log.Info("traffic flight spawned", "flight_id", flightID, "callsign", f.Callsign,
		"from", f.Origin, "to", f.Destination, "phase", fl.Phase)
	return true
}

// flyDeparture puts a departure at a free stand of its field.
func (s *spawner) flyDeparture(ctx context.Context, f timetable.Flight, now time.Time) {
	airport, found, err := s.data.dataset.Airport(ctx, f.Origin)
	if err != nil || !found {
		return
	}
	taken := s.stands[f.Origin]
	if taken == nil {
		taken = map[string]bool{}
		s.stands[f.Origin] = taken
	}
	stations, err := s.data.directory.At(ctx, f.Origin)
	if err != nil {
		return
	}
	tuned := firstOf(stations, contract.RoleDelivery, contract.RoleGround, contract.RoleTower)
	if tuned == 0 {
		return
	}
	until := ((f.Takeoff-s.timeOfDay(now))%timetable.Day + timetable.Day) % timetable.Day
	flightID := timetableFlightID(f, now, until)
	need := s.standNeed(ctx, f.ICAOType)
	stand := s.standFor(ctx, airport.Stands, taken, s.parked(ctx, airport), need, f, flightID, standHeldUntil(now, until))
	if stand == nil {
		return
	}
	f, _ = s.refit(ctx, f, flightID, geo.At(stand.LatitudeDeg, stand.LongitudeDeg), true)
	base := wire.TelemetrySnapshot{COM1FreqMHz: float64(tuned) / 1e6, ActiveCOM: 1, TransponderCode: 1200,
		AirportID: airport.ICAO, AirportName: airport.Name}
	fl := motion.Parked(motion.At(stand.LatitudeDeg, stand.LongitudeDeg), stand.HeadingDeg, airport.ElevationFt, motion.PerformanceOf(f.ICAOType))
	if s.board(ctx, f, flightID, fl, s.route(ctx, f, fl.State.Position), base, now) {
		taken[stand.Name] = true
		s.standOf[flightID] = [2]string{f.Origin, stand.Name}
		s.pilots.ReadyAt(flightID, callTime(f.Takeoff, s.timeOfDay(now), now))
		return
	}
	s.releaseStand(ctx, f.Origin, stand.Name, flightID)
}

// letGo ends every flown flight that has left the bubble, or has finished
// its flight and stood long enough at its stand.
func (s *spawner) letGo(ctx context.Context, pilots []realPilot, now time.Time) {
	for flightID, id := range s.spawned {
		state, found := s.fleet.Position(flightID)
		if !found {
			delete(s.spawned, flightID)
			continue
		}
		reason := ""
		switch {
		case !stillFlown(pilots, state.Position, s.cockpit.Tuned(flightID)):
			// Outside the bubble, and off every pilot's channel or past the
			// hearing ring on one.
			reason = "left_the_bubble"
		case state.OnGround && state.GroundspeedKts < 1 && s.landedAndStopped(flightID):
			since, ok := s.stopped[flightID]
			if !ok {
				s.stopped[flightID] = now
				break
			}
			if stood := now.Sub(since); stood >= strandedFor {
				reason = "stranded"
			} else if stood >= parkedFor && s.fleet.arrived(flightID) {
				reason = "parked"
			}
		default:
			// Moving again: its next stop is counted from the start.
			delete(s.stopped, flightID)
		}
		if reason == "" {
			continue
		}
		if err := s.cockpit.Leave(ctx, flightID, reason); err != nil {
			// Its session may not have ended, so it does not come back.
			s.log.Warn("traffic flight did not leave", "flight_id", flightID, "error", err)
		} else if !state.OnGround {
			s.letGoAloft(ctx, flightID, id, state.Position, now)
		}
		s.pilots.Forget(flightID)
		s.fleet.remove(flightID)
		if at, held := s.standOf[flightID]; held {
			s.releaseStand(ctx, at[0], at[1], flightID)
		}
		s.forget(flightID)
		s.roster.left(ctx, flightID)
		s.log.Info("traffic flight left", "flight_id", flightID, "reason", reason)
	}
}

// landedAndStopped is whether a flown flight has flown and stands still: at its
// stand, or on its way there, waiting for a taxi or for traffic.
func (s *spawner) landedAndStopped(flightID string) bool {
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	flown, found := s.fleet.flights[flightID]
	return found && flown.departed && flown.flight.Phase == motion.PhaseStopped
}
