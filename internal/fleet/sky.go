package fleet

import (
	"bytes"
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// sky is the aircraft this console flies, moving: each one's motion.Flight,
// stepped on a cadence, obeying what its pilot read back, and reported as the
// telemetry its cockpit publishes.
type sky struct {
	places motion.Places
	every  time.Duration

	// drawn is where each flight's newest sample is written for the
	// cockpits that draw it (docs/architecture/traffic.md, "Drawing"); nil
	// draws nothing.
	drawn picture

	mu      sync.Mutex
	flights map[string]*flown
	// pilots is every real pilot on the ground, where they last reported
	// (seePilots).
	pilots []motion.Neighbour
}

// picture is where the fleet's aircraft are written for the cockpits that draw them
// (redis.TrafficStore).
type picture interface {
	PutParticipant(ctx context.Context, p traffic.Participant) (bool, error)
	RemoveParticipant(ctx context.Context, flightID string) error
}

// Lead is how far ahead of the clock each aircraft is flown
// (docs/architecture/traffic.md, "Time"). A pilot never acts sooner than this
// after hearing an instruction (aipilot.ReactionMin), so the seconds already
// computed are never taken back.
const Lead = 2 * time.Second

type flown struct {
	// trajectory is every state computed, up to Lead ahead of the clock;
	// simulated is the moment the newest one is for.
	trajectory          motion.Trajectory
	simulated           time.Time
	flight              *motion.Flight
	origin, destination string
	departed            bool
	// base is what the telemetry carries that the flight does not: the radio
	// as the cockpit sets it, the field it started at.
	base wire.TelemetrySnapshot
	// who is how it is drawn: callsign, type, address.
	who traffic.Participant
	// drawnAt is when it was last written for drawing.
	drawnAt time.Time
	// drawnStill is whether it was standing still then.
	drawnStill bool
	// unclaimed is an aircraft the fleet keeps and this console has not
	// boarded: it is flown on for the others to see, and reported and drawn by
	// nobody here.
	unclaimed bool
	// resting is an aircraft standing at its stand between two flights, with no
	// crew (resting.go).
	resting bool
	// saved is the save an unclaimed one is flown on from.
	saved []byte
}

// boundFor is where a flight in the air is going, and where it is; false for
// one on the ground.
func (f *sky) boundFor(flightID string) (destination string, at motion.Point, flying bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found || flown.flight.State.OnGround {
		return "", motion.Point{}, false
	}
	return strings.ToUpper(strings.TrimSpace(flown.destination)), flown.flight.State.Position, true
}

// whereabouts is where a flight is, for saying which group it is in.
func (f *sky) whereabouts(flightID string, fieldAt func(string) *motion.Point) (whereabouts, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return whereabouts{}, false
	}
	return placed(flown.flight.State, flown.origin, flown.destination, flown.departed, fieldAt), true
}

func newSky(places motion.Places, drawn picture) *sky {
	return &sky{places: places, drawn: drawn, every: 250 * time.Millisecond, flights: map[string]*flown{}}
}

func (f *sky) add(flightID string, flight *motion.Flight, origin, destination string, toward *motion.Point, base wire.TelemetrySnapshot) {
	if toward != nil {
		flight.Toward(*toward)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	entry := &flown{flight: flight, origin: origin, destination: destination, base: base, simulated: now}
	entry.trajectory.Append(motion.Sample{At: now, State: flight.State})
	f.flights[flightID] = entry
}

// onGround is every flight standing or moving on the ground, and its type.
func (f *sky) onGround() []parkedAircraft {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []parkedAircraft
	for _, flown := range f.flights {
		if s := flown.flight.State; s.OnGround {
			out = append(out, parkedAircraft{at: s.Position, icaoType: flown.who.ICAOType, resting: flown.resting})
		}
	}
	return out
}

// airborne is where every flight in the air is.
func (f *sky) airborne() []airborneAt {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []airborneAt
	for _, flown := range f.flights {
		if s := flown.flight.State; !s.OnGround {
			out = append(out, airborneAt{at: s.Position, altitudeFt: s.AltitudeFt})
		}
	}
	return out
}

// comingIn is the type of every aircraft that will want a stand at a field soon: in
// the air within standsWithinNM of it, or landed and not at a stand yet.
func (f *sky) comingIn(airport string, field motion.Point) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, flown := range f.flights {
		if !flown.departed && flown.flight.State.OnGround || flown.flight.Arrived() || !strings.EqualFold(strings.TrimSpace(flown.destination), airport) ||
			motion.DistanceNM(flown.flight.State.Position, field) > standsWithinNM {
			continue
		}
		out = append(out, flown.who.ICAOType)
	}
	return out
}

// offStand is whether a flight has gone from the stand it was boarded at: pushed back
// and past it, or in the air.
func (f *sky) offStand(flightID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	return found && flown.flight.Phase != motion.PhaseParked && flown.flight.Phase != motion.PhasePushback
}

// rest marks an aircraft as resting between two flights.
func (f *sky) rest(flightID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if flown, found := f.flights[flightID]; found {
		flown.resting = true
	}
}

// Position is where a flown flight is now, from its trajectory.
func (f *sky) Position(flightID string) (motion.State, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return motion.State{}, false
	}
	if s, ok := flown.trajectory.At(time.Now()); ok {
		return s, true
	}
	return flown.flight.State, true
}

// noseGear is where a flown flight's nose gear is now: what stands on a stand's
// published place, which the aircraft's own position is back from.
func (f *sky) noseGear(flightID string) (motion.Point, bool) {
	state, found := f.Position(flightID)
	if !found {
		return motion.Point{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return motion.Point{}, false
	}
	return motion.NoseGear(state, flown.flight.Perf), true
}

// Ahead is a flown flight's newest sample: the future, for drawing.
func (f *sky) Ahead(flightID string) (motion.Sample, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return motion.Sample{}, false
	}
	return flown.trajectory.Newest()
}

// standClear is how far an aircraft has to be from a stand for the stand to
// be free.
const standClear = 40.0 // metres

// occupied is whether any flown aircraft is on a spot.
func (f *sky) occupied(spot motion.Point) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, flown := range f.flights {
		if motion.DistanceNM(flown.flight.State.Position, spot)*motion.MetresPerNM < standClear {
			return true
		}
	}
	return false
}

// IDs is every flight this console flies. An unclaimed one is not.
func (f *sky) IDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.flights))
	for id, flown := range f.flights {
		if !flown.unclaimed {
			out = append(out, id)
		}
	}
	return out
}

// has is whether a flight is in this console's sky, unclaimed ones too.
func (f *sky) has(flightID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, found := f.flights[flightID]
	return found
}

func (f *sky) remove(flightID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.flights, flightID)
}

// position is the cockpit's telemetry source for one flight.
func (f *sky) position(flightID string) aipilot.Position {
	return func(time.Time) wire.TelemetrySnapshot {
		f.mu.Lock()
		defer f.mu.Unlock()
		flown, found := f.flights[flightID]
		if !found {
			return wire.TelemetrySnapshot{}
		}
		// ATC sees the present, never a computed future.
		s, ok := flown.trajectory.At(time.Now())
		if !ok {
			s = flown.flight.State
		}
		out := flown.base
		out.LatitudeDeg, out.LongitudeDeg = s.Position.LatitudeDeg, s.Position.LongitudeDeg
		out.AltitudeFtMSL, out.HeadingTrueDeg, out.OnGround = s.AltitudeFt, s.HeadingDeg, s.OnGround
		out.GroundspeedKts, out.IndicatedAirspeedKts, out.VerticalSpeedFPM = s.GroundspeedKts, s.IndicatedKts(), s.VerticalSpeedFPM
		pressure := s.AltitudeFt
		out.PressureAltitudeFt = &pressure
		out.HeightAGLFt = 0
		return out
	}
}

// arrived is the pilots' Arrived hook: a flight that departed, landed and
// taxied in to its stand.
func (f *sky) arrived(flightID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	return found && flown.departed && flown.flight.Arrived()
}

// stoppedForTraffic is what the pilot can report from the motion of its own aircraft.
func (f *sky) stoppedForTraffic(flightID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	return found && flown.flight.StoppedForTraffic()
}

// unableApproach is the pilots' UnableApproach hook.
func (f *sky) unableApproach(flightID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	return found && flown.flight.UnableApproach()
}

// standing is the pilots' Standing hook.
func (f *sky) standing(flightID string) (motion.Standing, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return motion.Standing{}, false
	}
	return flown.flight.Standing()
}

// obey is the pilots' Fly hook: what an AI pilot read back, flown. Until it
// has departed the instructions are about its origin; after, its
// destination.
func (f *sky) obey(flightID string, elements []contract.Element) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return
	}
	airport := flown.origin
	if flown.departed {
		airport = flown.destination
	}
	flown.flight.Obey(elements, airport, f.places)
}

// run steps every flight until the context ends.
func (f *sky) run(ctx context.Context) error {
	ticker := time.NewTicker(f.every)
	defer ticker.Stop()
	drawing := time.NewTicker(drawEvery)
	defer drawing.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-drawing.C:
			f.draw(ctx)
		case now := <-ticker.C:
			f.flyTo(now.Add(Lead))
		}
	}
}

// flyTo flies every aircraft up to a moment, a step at a time: what is computed
// is appended and final.
//
// They are flown together, the ones furthest behind first, and each sees the
// others as they were a step ago. An aircraft flown through the seconds it
// missed on its own would meet the others where they stood before or after it:
// UAL2771 had not been taken over yet when SKW5402, 65 metres behind it, was
// flown through it.
func (f *sky) flyTo(target time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for {
		next := target
		for _, flown := range f.flights {
			if flown.simulated.Before(next) {
				next = flown.simulated
			}
		}
		if !next.Before(target) {
			return
		}
		if next = next.Add(f.every); next.After(target) {
			next = target
		}
		f.keepDistance()
		for _, flown := range f.flights {
			if !flown.simulated.Before(next) {
				continue
			}
			flown.flight.Advance(next.Sub(flown.simulated).Seconds())
			flown.simulated = next
			flown.trajectory.Append(motion.Sample{At: next, State: flown.flight.State})
			if flown.flight.Phase == motion.PhaseAirborne {
				flown.departed = true
			}
		}
	}
}

// keepDistance gives every flight the others on the ground around it, as they
// were last stepped, so a taxi stops behind the aircraft ahead. A parked
// aircraft of the fleet's is left out: one standing on another's stand would
// hold it short of the gate forever. An unclaimed one counts like any other:
// whoever flies it, it is there.
//
// A real pilot is included wherever they are, parked or not: an AI aircraft
// stopped short of an occupied gate can be sorted out on the radio, and one
// parked inside a pilot cannot. A pilot's position is a second or two behind
// the fleet's own, which at taxi speed is well inside the distance a taxi
// stops behind.
func (f *sky) keepDistance() {
	type onGround struct {
		id string
		motion.Neighbour
	}
	ground := make([]onGround, 0, len(f.flights))
	for id, flown := range f.flights {
		if flown.flight.State.OnGround && flown.flight.Phase != motion.PhaseParked {
			n := flown.flight.Neighbour()
			n.FlightID = id
			ground = append(ground, onGround{id, n})
		}
	}
	for id, flown := range f.flights {
		if flown.flight.Phase == motion.PhaseParked {
			continue // going nowhere, and there may be a hundred of them
		}
		if !flown.flight.State.OnGround {
			flown.flight.Traffic(nil)
			continue
		}
		var others []motion.Neighbour
		within := flown.flight.WatchM()
		near := func(n *motion.Neighbour) bool {
			// By latitude alone first: every step asks this of every pair.
			if math.Abs(n.State.Position.LatitudeDeg-flown.flight.State.Position.LatitudeDeg)*60*motion.MetresPerNM > within+motion.FollowM {
				return false
			}
			return motion.DistanceNM(n.State.Position, flown.flight.State.Position)*motion.MetresPerNM <= within
		}
		for i := range ground {
			if other := &ground[i]; other.id != id && near(&other.Neighbour) {
				others = append(others, other.Neighbour)
				others[len(others)-1].First = other.id < id
			}
		}
		for i := range f.pilots {
			if near(&f.pilots[i]) {
				others = append(others, f.pilots[i])
			}
		}
		flown.flight.Traffic(others)
	}
}

// seePilots is where the real pilots on the ground are now, for the taxis
// around them to keep their distance from.
func (f *sky) seePilots(pilots []motion.Neighbour) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pilots = pilots
}

// alone clears the real pilots from an empty sky, and reports whether it is
// empty.
func (f *sky) alone() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.flights) > 0 {
		return false
	}
	f.pilots = nil
	return true
}

// flownState is what the fleet keeps of one aircraft it flies: the flight as
// data at the moment its newest sample is for, and everything around it the
// telemetry and the drawing carry.
type flownState struct {
	Flight      motion.Snapshot        `json:"flight"`
	Simulated   time.Time              `json:"simulated"`
	Origin      string                 `json:"origin,omitempty"`
	Destination string                 `json:"destination,omitempty"`
	Departed    bool                   `json:"departed,omitempty"`
	Resting     bool                   `json:"resting,omitempty"`
	Base        wire.TelemetrySnapshot `json:"base"`
	Who         traffic.Participant    `json:"who"`
}

// state is one flown flight as data.
func (f *sky) state(flightID string) (flownState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	if !found {
		return flownState{}, false
	}
	return flownState{Flight: flown.flight.Snapshot(), Simulated: flown.simulated,
		Origin: flown.origin, Destination: flown.destination, Departed: flown.departed, Resting: flown.resting,
		Base: flown.base, Who: flown.who}, true
}

// restored is a flight as another console left it. Its clock is the moment its
// state was for, so the next steps compute the seconds nobody flew it and bring
// it to where it would have been. Nothing already drawn is taken back.
func (f *sky) restored(s *flownState) (*flown, error) {
	flight, err := motion.Restore(s.Flight, f.places)
	if err != nil {
		return nil, err
	}
	entry := &flown{flight: flight, origin: s.Origin, destination: s.Destination, departed: s.Departed, resting: s.Resting,
		base: s.Base, who: s.Who, simulated: s.Simulated}
	entry.trajectory.Append(motion.Sample{At: s.Simulated, State: flight.State})
	return entry, nil
}

// keptFlight is a flight the fleet keeps, and the save it was read from.
type keptFlight struct {
	flown flownState
	saved []byte
}

// expect puts every aircraft the fleet keeps and this console has not boarded
// in the sky, all at once, and takes out the unclaimed ones no longer kept. One
// already there from the same save flies on as it is. One that cannot be
// restored is left out, for whoever claims it to give up.
//
// pilots is every real pilot on the ground now. A console that has just taken
// the fleet has seen none of them, and is about to fly its taxis through all the
// seconds they missed.
func (f *sky) expect(kept map[string]keptFlight, pilots []motion.Neighbour) {
	arriving := map[string]*flown{}
	for id, k := range kept {
		if f.fliesFrom(id, k.saved) {
			continue
		}
		if entry, err := f.restored(&k.flown); err == nil {
			entry.unclaimed, entry.saved = true, k.saved
			arriving[id] = entry
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(kept) > 0 {
		f.pilots = pilots
	}
	for id, flown := range f.flights {
		if _, still := kept[id]; flown.unclaimed && !still {
			delete(f.flights, id)
		}
	}
	for id, entry := range arriving {
		if have, found := f.flights[id]; !found || have.unclaimed {
			f.flights[id] = entry
		}
	}
}

// fliesFrom is whether an unclaimed flight is flown on from this save.
func (f *sky) fliesFrom(flightID string, saved []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	flown, found := f.flights[flightID]
	return found && flown.unclaimed && flown.saved != nil && bytes.Equal(flown.saved, saved)
}

// resume makes a flight another console left this console's own. One expected
// from the same save has been flown on with the others already, and stays where
// that brought it.
func (f *sky) resume(flightID string, s *flownState, saved []byte) error {
	entry, err := f.restored(s)
	if err != nil {
		return err
	}
	onItsWay := f.fliesFrom(flightID, saved)
	f.mu.Lock()
	defer f.mu.Unlock()
	if flown, found := f.flights[flightID]; found && onItsWay {
		entry = flown
	}
	entry.unclaimed, entry.saved = false, nil
	f.flights[flightID] = entry
	return nil
}

// unclaim is a flight this console no longer has aboard, or could not board. It
// stays in the sky for the others to keep clear of, until expect finds it is no
// longer kept.
func (f *sky) unclaim(flightID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if flown, found := f.flights[flightID]; found {
		flown.unclaimed, flown.saved = true, nil
	}
}
