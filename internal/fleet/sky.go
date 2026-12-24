package fleet

import (
	"context"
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
	drawn traffic.Store

	mu      sync.Mutex
	flights map[string]*flown
	// pilots is every real pilot on the ground, where they last reported
	// (seePilots).
	pilots []motion.Neighbour
}

// Lead is how far ahead of the clock each aircraft is flown
// (docs/architecture/traffic.md, D7). A pilot never acts sooner than this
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

func newSky(places motion.Places, drawn traffic.Store) *sky {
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
			out = append(out, parkedAircraft{at: s.Position, icaoType: flown.who.ICAOType})
		}
	}
	return out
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

// IDs is every flight flown.
func (f *sky) IDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.flights))
	for id := range f.flights {
		out = append(out, id)
	}
	return out
}

// has is whether this console flies a flight.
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
		// What ATC sees is the present, never a computed future.
		s, ok := flown.trajectory.At(time.Now())
		if !ok {
			s = flown.flight.State
		}
		out := flown.base
		out.LatitudeDeg, out.LongitudeDeg = s.Position.LatitudeDeg, s.Position.LongitudeDeg
		out.AltitudeFtMSL, out.HeadingTrueDeg, out.OnGround = s.AltitudeFt, s.HeadingDeg, s.OnGround
		out.GroundspeedKts, out.IndicatedAirspeedKts, out.VerticalSpeedFPM = s.GroundspeedKts, s.GroundspeedKts, s.VerticalSpeedFPM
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
			f.mu.Lock()
			f.keepDistance()
			for _, flown := range f.flights {
				// Up to Lead ahead of the clock, a step at a time: what is
				// computed is appended and final.
				target := now.Add(Lead)
				for flown.simulated.Before(target) {
					step := min(f.every, target.Sub(flown.simulated))
					flown.flight.Advance(step.Seconds())
					flown.simulated = flown.simulated.Add(step)
					flown.trajectory.Append(motion.Sample{At: flown.simulated, State: flown.flight.State})
				}
				if flown.flight.Phase == motion.PhaseAirborne {
					flown.departed = true
				}
			}
			f.mu.Unlock()
		}
	}
}

// keepDistance gives every flight the others on the ground around it, as
// they were last stepped, so a taxi stops behind the aircraft ahead rather
// than inside it. A parked aircraft of the fleet's is left out: one standing
// on another's stand would hold it short of the gate forever.
//
// A real pilot is in it wherever they are, parked or not. Ground sends nobody
// to a stand somebody is on, and if it ever did, an AI aircraft stopped short
// of the gate can be sorted out on the radio, where one parked inside a pilot
// cannot. A pilot is where they last reported, a second or two behind the
// fleet's own aircraft, which are flown Lead ahead: at taxi speed that is
// well inside the distance a taxi stops behind.
func (f *sky) keepDistance() {
	ground := make(map[string]motion.Neighbour, len(f.flights))
	for id, flown := range f.flights {
		if flown.flight.State.OnGround && flown.flight.Phase != motion.PhaseParked {
			ground[id] = flown.flight.Neighbour()
		}
	}
	for id, flown := range f.flights {
		others := make([]motion.Neighbour, 0, len(ground))
		near := func(n motion.Neighbour) bool {
			return motion.DistanceNM(n.State.Position, flown.flight.State.Position)*motion.MetresPerNM <= 2*motion.FollowM
		}
		for other, neighbour := range ground {
			if other != id && near(neighbour) {
				others = append(others, neighbour)
			}
		}
		for _, pilot := range f.pilots {
			if near(pilot) {
				others = append(others, pilot)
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

// flownState is what the fleet keeps of one aircraft it flies: the flight as
// data at the moment its newest sample is for, and everything around it the
// telemetry and the drawing carry.
type flownState struct {
	Flight      motion.Snapshot        `json:"flight"`
	Simulated   time.Time              `json:"simulated"`
	Origin      string                 `json:"origin,omitempty"`
	Destination string                 `json:"destination,omitempty"`
	Departed    bool                   `json:"departed,omitempty"`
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
		Origin: flown.origin, Destination: flown.destination, Departed: flown.departed,
		Base: flown.base, Who: flown.who}, true
}

// resume flies a flight on from where another console left it. Its clock is
// the moment its state was for: the next step catches it up to the present
// and Lead ahead, computing the seconds nobody flew it as it would have
// flown them, so it is where it would have been and nothing drawn is taken
// back.
func (f *sky) resume(flightID string, s flownState) error {
	flight, err := motion.Restore(s.Flight, f.places)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	entry := &flown{flight: flight, origin: s.Origin, destination: s.Destination, departed: s.Departed,
		base: s.Base, who: s.Who, simulated: s.Simulated}
	entry.trajectory.Append(motion.Sample{At: s.Simulated, State: flight.State})
	f.flights[flightID] = entry
	return nil
}
