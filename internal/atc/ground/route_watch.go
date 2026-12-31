package ground

import (
	"container/heap"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Watching that an aircraft taxis the way it was sent (docs/ground.md).
//
// There are two watches. watchWrongRunway is the guard: an aircraft off its
// route with a runway ahead is told to hold position at once. watchRoute is the
// correction: an aircraft on the wrong taxiway, or on the right one the wrong
// way, is told so and given a route from where it is. Both look only at what
// the aircraft does.
//
// The distances come from recorded taxis and from wrong turns simulated on real
// field diagrams.
const (
	// joinedMeters is how close to its route an aircraft is when it is on it.
	// Aircraft following their routes stay just inside it.
	joinedMeters = 20.0
	// strayedMeters is how far from every leg of its route an aircraft is when
	// it has left it. Between the two is neither, so one wandering about the
	// line is not found and lost on every report.
	strayedMeters = 30.0
	// strayedForMeters is how far it goes on from where it was first seen off
	// the route before Ground says so. Much less, and aircraft still turning
	// onto their routes are called wrong.
	strayedForMeters = 25.0
	// strayedStanding is the same for one that stopped: a pilot who stops on
	// the wrong taxiway knows something is wrong.
	strayedStanding = 10 * time.Second
	// neverJoinedMeters is how much further from a route it has not reached an
	// aircraft has to be than when it was sent. A route starts at the nearest
	// charted point, which can be 250 metres away.
	neverJoinedMeters = 40.0
	// alongTaxiwayDeg is how nearly an aircraft points along a taxiway to be
	// taxiing on it rather than across it.
	alongTaxiwayDeg = 45.0
	// wrongWayDeg and wrongWayMeters are an aircraft going back along its
	// route, and for how long before Ground says so.
	wrongWayDeg    = 120.0
	wrongWayMeters = 60.0
	// guardMeters is how close to a runway's centreline an aircraft off its
	// route is stopped, and how far clear of it the stop is over.
	guardMeters = 180.0
	// closingLookMeters and closingShare are an aircraft taxiing toward a
	// runway rather than beside it: this far ahead, it is nearer by at least
	// half of that.
	closingLookMeters = 60.0
	closingShare      = 0.5
	// pilotCallingWindow is how long a transmission made since the aircraft
	// left its route holds the correction. They are probably saying so.
	pilotCallingWindow = 20 * time.Second
	// correctedFor is how long a correction is right from where the aircraft
	// has got to. Said later than that, it is worked out again instead.
	correctedFor = 15 * time.Second
	// stopObeyedWithin is how long after "hold position" an aircraft may still
	// be rolling to its stop. One rolling on its route after that has gone on
	// by itself.
	stopObeyedWithin = 45 * time.Second
)

const (
	eventRouteWatched   = "ground.route_watched"
	eventRouteCorrected = "ground.route_corrected"
	eventPathAdopted    = "ground.taxi_path_adopted"
)

// Why an aircraft's route was corrected.
const (
	deviationOffRoute = "off_route"
	deviationWrongWay = "wrong_way"
	// deviationReported is the pilot saying so first.
	deviationReported = "reported"
)

// RouteWatch is what Ground has seen of an aircraft against the route it was
// given. A new instruction starts it again.
type RouteWatch struct {
	// Joined is the aircraft having been on its route. StartMeters is how far
	// from it the aircraft was when Ground began to look.
	Joined      bool    `json:"joined,omitempty"`
	StartMeters float64 `json:"startMeters,omitempty"`
	// OffSince, OffAt and TurnsAtOff are when and where it was first seen off
	// its route, and how many transmissions the pilot had made by then.
	// WrongWay is that it is on the route, going back along it.
	OffSince   time.Time `json:"offSince,omitzero"`
	OffAt      geo.Point `json:"offAt,omitzero"`
	TurnsAtOff uint64    `json:"turnsAtOff,omitempty"`
	WrongWay   bool      `json:"wrongWay,omitempty"`
	// TurningRound is a pilot given a route that begins behind them. How
	// they turn is theirs, and they are not told again until they have.
	TurningRound bool `json:"turningRound,omitempty"`
	// Told is a pilot told they are off a route Ground has no other for.
	Told bool `json:"told,omitempty"`
	// Runway is the one the guard stopped the aircraft short of, AlertID the
	// transmission that did, and Repeated that it has been said twice.
	Runway   string `json:"runway,omitempty"`
	AlertID  string `json:"alertId,omitempty"`
	Repeated bool   `json:"repeated,omitempty"`
	// HeldSince is when the guard told the aircraft to hold position, until it
	// is told to go on, and ContinueID the transmission telling it to.
	HeldSince  time.Time `json:"heldSince,omitzero"`
	ContinueID string    `json:"continueId,omitempty"`
	// OwedSince is when a correction still unsaid was first decided, which is
	// its place in line on a busy channel.
	OwedSince time.Time `json:"owedSince,omitzero"`
}

// RouteCorrection is a correction not yet known to have been heard, with the
// instruction it replaced.
type RouteCorrection struct {
	ID       string          `json:"id"`
	Since    time.Time       `json:"since"`
	Replaced TaxiInstruction `json:"replaced"`
	// HeldSince is the watch's, for a pilot who does not hear this and is
	// still holding.
	HeldSince time.Time `json:"heldSince,omitzero"`
}

// routeWatched is the watch having seen something new.
type routeWatched struct {
	Watch RouteWatch `json:"watch"`
}

// routeCorrected is an aircraft told it is not on its route. The new route is
// the taxiIssued beside it, or the taxiHeldForTraffic; Unable is neither.
type routeCorrected struct {
	RouteCorrection
	Why string `json:"why"`
	// On is the taxiway it was on.
	On           string `json:"on,omitempty"`
	TurningRound bool   `json:"turningRound,omitempty"`
	Unable       bool   `json:"unable,omitempty"`
}

// pathAdopted is an aircraft on a way Ground did not plan that still follows
// the taxiways it was given, in order. The words stand; the way they are
// driven is the aircraft's.
type pathAdopted struct {
	ID       string            `json:"id"`
	Path     []string          `json:"path"`
	Taxi     *contract.Element `json:"taxi,omitempty"`
	Reserved time.Time         `json:"reserved"`
	// ReservedTo is TaxiInstruction.ReservedTo for the new path.
	ReservedTo string `json:"reservedTo,omitempty"`
	// Holds is the same hold shorts, with their places on the new path.
	Holds []HoldPoint `json:"holds,omitempty"`
}

// routeWatchable is an aircraft Ground is taxiing on a route it has heard.
// Read back or not: a pilot who misheard the route is the one most likely to
// be on another.
func routeWatchable(state State, input contract.Input) bool {
	taxi := state.Taxi
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	return taxi != nil && taxi.Heard && !taxi.Unspoken && len(taxi.Path) >= 2 &&
		!state.HandedToTower && state.AwayAtTower == "" && state.OfferedToTower == "" && !state.Emergency &&
		ownship.OnGround && ownshipPosition.Usable()
}

// rolling is an aircraft taxiing forward. One being pushed moves too, tail
// first, and which way it points says nothing about where it is going.
func rolling(ownship contract.AircraftState) bool {
	return ownship.GroundspeedKts > spacingMovingKts &&
		(!ownship.GroundTrackKnown || headingDifference(ownship.GroundTrackDeg, ownship.HeadingDeg) <= reverseDeg)
}

// strayed reports a distance from the route that is off it: more than the line
// it is judged by, and for an aircraft still on its way to the route, further
// than it started.
func (w *RouteWatch) strayed(meters float64) bool {
	return meters > strayedMeters && (w.Joined || meters > w.StartMeters+neverJoinedMeters)
}

// leftRoute begins the record of an aircraft leaving its route.
func (w *RouteWatch) leftRoute(input contract.Input, wrongWay bool) RouteWatch {
	out := *w
	out.OffSince, out.OffAt = input.Since(), input.World.Ownship.Position()
	out.TurnsAtOff, out.WrongWay = input.Flight.TurnsCaptured, wrongWay
	return out
}

// backOnRoute ends it.
func (w *RouteWatch) backOnRoute() RouteWatch {
	out := *w
	out.OffSince, out.OffAt, out.TurnsAtOff, out.WrongWay = time.Time{}, geo.Point{}, 0, false
	return out
}

// noteRoute is the watch brought up to this report, recorded only where
// something in it changed.
func noteRoute(rec *recorder, field *diagram, state State, input contract.Input) RouteWatch {
	if !routeWatchable(state, input) {
		return state.RouteWatch
	}
	watch := state.RouteWatch
	ownship, path := input.World.Ownship, state.Taxi.Path
	meters := field.metersFromRoute(path, ownship)
	if math.IsInf(meters, 1) {
		return watch
	}
	if unseen := (RouteWatch{HeldSince: watch.HeldSince}); watch == unseen {
		// The first look at a new route. One that begins behind the aircraft was
		// given knowing it (traffic ahead, a new gate), and turning round to it
		// is not going the wrong way.
		against, known := field.againstRoute(path, ownship)
		watch.StartMeters, watch.TurningRound = meters, known && against
	}
	switch {
	case meters <= joinedMeters:
		watch.Joined, watch.Told = true, false
		watch.Runway, watch.AlertID, watch.Repeated = "", "", false
		against, known := field.againstRoute(path, ownship)
		switch {
		case !known:
		case !against:
			watch = watch.backOnRoute()
			watch.TurningRound, watch.OwedSince = false, time.Time{}
		case rolling(ownship) && !watch.TurningRound && (watch.OffSince.IsZero() || !watch.WrongWay):
			watch = watch.leftRoute(input, true)
		}
	case watch.strayed(meters):
		if _, on := field.taxiwayUnder(ownship); on && rolling(ownship) && (watch.OffSince.IsZero() || watch.WrongWay) {
			watch = watch.leftRoute(input, false)
		}
	}
	if watch.Runway != "" {
		if runway, known := field.surface.FindRunway(watch.Runway); known {
			if meters, measured := metersFromRunway(runway, ownship); measured && meters > guardMeters {
				watch.Runway, watch.AlertID, watch.Repeated = "", "", false
			}
		}
	}
	if watch != state.RouteWatch {
		rec.Add(eventRouteWatched, routeWatched{Watch: watch})
	}
	return watch
}

// watchWrongRunway stops an aircraft that is off its route and taxiing toward a
// runway.
//
// watchHoldShort watches only the runway the instruction named, within
// incursionMeters of its centreline, which is past most hold lines. This
// watches every runway from guardMeters, including the one the aircraft was
// sent to, because it may be entering by the wrong entrance. It does not wait
// for the deviation to be confirmed or for the aircraft to be on a named
// taxiway.
//
// A runway the route itself taxis along does not count. The alert is said once,
// and once more if the aircraft keeps rolling.
func watchWrongRunway(rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	ownship := input.World.Ownship
	if !routeWatchable(state, input) || !rolling(ownship) {
		return contract.Outcome{}, false, nil
	}
	watch, path := state.RouteWatch, state.Taxi.Path
	if !watch.strayed(field.metersFromRoute(path, ownship)) {
		return contract.Outcome{}, false, nil
	}
	runway, meters, found := field.runwayAhead(ownship, path)
	if !found || watch.Runway != "" && (watch.Repeated || meters > incursionMeters) {
		return contract.Outcome{}, false, nil
	}
	if watch.TurningRound && meters > incursionMeters {
		// Turning round takes more room than a taxiway has, and points the
		// aircraft at whatever is beside it on the way.
		return contract.Outcome{}, false, nil
	}
	name := field.flowEnd(runway.Ends[0].Ident, state.Taxi.Flow)
	if state.AlertedRunway != "" && samePavement(field, name, state.AlertedRunway) {
		// Told already, by the watch on the runway it was to hold short of.
		return contract.Outcome{}, false, nil
	}
	if watch.OffSince.IsZero() || watch.WrongWay {
		watch = watch.leftRoute(input, false)
	}
	watch.Repeated = watch.Runway != ""
	watch.Runway, watch.AlertID, watch.HeldSince = name, input.TransmissionID(), input.Since()
	rec.Add(eventRouteWatched, routeWatched{Watch: watch})
	outcome, err := rec.instruct(input, contract.CategorySafetyAlert, holdPositionWords(input.Flight.Callsign, name),
		[]contract.Element{contract.Actionless(contract.ElementHoldPosition)})
	return outcome, true, err
}

// stopOutstanding is an aircraft the guard stopped that has not been given its
// way on from there.
func (w *RouteWatch) stopOutstanding() bool { return w.Runway != "" }

// watchRoute tells an aircraft that is not on its route, and gives it one from
// where it is.
//
// The route is planned as a runway change is, so the pavement is taken before
// it is spoken and it needs its readback. It starts with the piece of taxiway
// the aircraft is on, the way it is rolling. A rolling aircraft is not stopped
// first, unless a runway is ahead of it.
func (m *Module) watchRoute(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !routeWatchable(state, input) || state.SpacingHeld != "" {
		return contract.Outcome{}, false, nil
	}
	watch, ownship := state.RouteWatch, input.World.Ownship
	meters := field.metersFromRoute(state.Taxi.Path, ownship)
	// One still holding where it was stopped is not rolling, and would never be
	// seen to leave its route again.
	stopped := watch.stopOutstanding() || !watch.HeldSince.IsZero() && watch.strayed(meters)
	if !stopped && !watch.confirmed(meters, input) {
		return contract.Outcome{}, false, nil
	}
	under, on := field.taxiwayUnder(ownship)
	if stopped {
		if _, _, toward := field.runwayAhead(ownship, state.Taxi.Path); toward && rolling(ownship) {
			// Told to hold position, and still rolling at the runway. The new
			// route waits until they have stopped or turned away.
			return contract.Outcome{}, false, nil
		}
	} else if !on {
		return contract.Outcome{}, false, nil
	}
	if input.PilotIsAnswering(watch.TurnsAtOff) && input.Since().Sub(watch.OffSince) < pilotCallingWindow {
		outcome, err := rec.Silent("ground_pilot_may_be_saying_they_are_off_route")
		return outcome, true, err
	}
	if on && !stopped && !watch.WrongWay {
		if path, fits := field.alongTheWords(*state.Taxi, under); fits {
			return m.adoptPath(ctx, rec, field, state, input, path)
		}
	}
	why := deviationOffRoute
	if watch.WrongWay {
		why = deviationWrongWay
	}
	change := amendment{Reason: deviationWords(why, under.Taxiway)}
	if on {
		change.On = &under
	}
	outcome, err := m.correctRoute(ctx, rec, state, input, field, why, destinationSlot(*state.Taxi), change)
	if err == nil && outcome.Transmission != nil {
		outcome.Transmission.StaleAt = input.Since().Add(correctedFor)
		outcome.Transmission.OwedSince = watch.OwedSince
	}
	return outcome, true, err
}

// watchStopped sends on an aircraft the guard stopped that is back on its route.
// It was told to hold position, and holds until it is told otherwise. One stopped going
// onto the runway of its hold short is offered to Tower instead: only Tower can let it
// go on from there.
func (m *Module) watchStopped(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	watch, ownship := state.RouteWatch, input.World.Ownship
	if watch.HeldSince.IsZero() || watch.stopOutstanding() || !routeWatchable(state, input) || state.SpacingHeld != "" ||
		watch.strayed(field.metersFromRoute(state.Taxi.Path, ownship)) {
		return contract.Outcome{}, false, nil
	}
	if ownship.GroundspeedKts > spacingMovingKts {
		if input.Since().Sub(watch.HeldSince) > stopObeyedWithin {
			watch.HeldSince = time.Time{}
			rec.Add(eventRouteWatched, routeWatched{Watch: watch})
		}
		return contract.Outcome{}, false, nil
	}
	if runway, known := field.surface.FindRunway(state.AlertedRunway); known &&
		(closingOn(runway, ownship) || !field.lineAhead(*state.Taxi, ownship)) {
		outcome, err := m.offerCrossing(ctx, rec, state, field, *state.Taxi, state.AlertedRunway, input)
		return outcome, true, err
	}
	watch.HeldSince, watch.ContinueID = time.Time{}, input.TransmissionID()
	rec.Add(eventRouteWatched, routeWatched{Watch: watch})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, goOnWords(input.Flight.Callsign, state.Taxi),
		[]contract.Element{contract.Actionless(contract.ElementContinueTaxi)})
	return outcome, true, err
}

// lineAhead reports a hold line for the runway to hold short of still ahead of the
// aircraft on its route.
func (d *diagram) lineAhead(taxi TaxiInstruction, ownship contract.AircraftState) bool {
	leg, nearest := -1, math.Inf(1)
	for i := 0; i+1 < len(taxi.Path); i++ {
		from, fromKnown := d.nodes[taxi.Path[i]]
		to, toKnown := d.nodes[taxi.Path[i+1]]
		if !fromKnown || !toKnown {
			continue
		}
		if meters := metersToSegment(ownship.LatitudeDeg, ownship.LongitudeDeg, from, to); meters < nearest {
			leg, nearest = i, meters
		}
	}
	return leg >= 0 && slices.ContainsFunc(taxi.Path[leg+1:], func(id string) bool {
		node := d.nodes[id]
		return node.Kind == contract.SurfaceRunwayHold && samePavement(d, node.Runway, taxi.HoldShort)
	})
}

// confirmed is a deviation that has lasted: long enough that it is the way the
// aircraft is going and not a wide corner.
func (w *RouteWatch) confirmed(meters float64, input contract.Input) bool {
	if w.OffSince.IsZero() || w.Told {
		return false
	}
	ownship := input.World.Ownship
	gone := w.OffAt.SurfaceMeters(ownship.Position())
	if w.WrongWay {
		return rolling(ownship) && gone >= wrongWayMeters
	}
	if !w.strayed(meters) {
		return false
	}
	return gone >= strayedForMeters ||
		ownship.GroundspeedKts <= spacingMovingKts && input.Since().Sub(w.OffSince) >= strayedStanding
}

// correctRoute is the correction said: the new route with the reason before
// it, "hold position" where traffic has the only way, or "unable" where there
// is none.
func (m *Module) correctRoute(ctx context.Context, rec *recorder, state State, input contract.Input, field *diagram, why, destination string, change amendment) (contract.Outcome, error) {
	corrected := routeCorrected{
		ID: input.TransmissionID(), Since: input.Since(), Replaced: *state.Taxi,
		Why: why,
	}
	corrected.HeldSince = state.RouteWatch.HeldSince
	if change.On != nil {
		corrected.On = change.On.Taxiway
	}
	if owed := state.RouteWatch.OwedSince; !owed.IsZero() {
		corrected.Since = owed
	}
	judged := judgement{Intent: intentTaxiRequest, Confidence: 1, Slots: contract.Slots{"destination": destination}}
	outcome, err := m.taxiAround(ctx, &recorder{}, state, input, judged, change)
	if err != nil {
		return contract.Outcome{}, err
	}
	switch issued, ok := issuedIn(outcome); {
	case ok:
		against, known := field.againstRoute(issued.Path, input.World.Ownship)
		corrected.TurningRound = known && against
	default:
		corrected.Unable = !holdsForTraffic(outcome)
	}
	event, err := contract.Event(eventRouteCorrected, corrected)
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append(append(append([]contract.DomainEvent{}, rec.Events...), outcome.Events...), event)
	return outcome, nil
}

// reportedOffRoute answers a pilot who says they missed a turn or are on the
// wrong taxiway. They get a route from where they are, to where they were going
// or to the place they now name, without being told what they have just said.
// One who turns out to be on the route is told the next piece of it.
func (m *Module) reportedOffRoute(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	if state.Taxi == nil {
		if namesAPlace(slot(judged, "destination")) {
			return m.taxi(ctx, rec, state, input, judged)
		}
		return rec.speak(input, contract.CategoryAdvisory, sayDestinationWords(input.Flight.Callsign))
	}
	if words, held := heldForSpacing(state, input); held {
		return rec.speak(input, contract.CategoryInstruction, words)
	}
	field, issue := m.field(ctx, input)
	if field == nil {
		return rec.noDiagram(input, issue)
	}
	destination := destinationSlot(*state.Taxi)
	if said := slot(judged, "destination"); namesAPlace(said) {
		destination = said
	} else if field.follows(state.Taxi.Path, input.World.Ownship) {
		if step, words, ok := nextStep(field, *state.Taxi, input); ok {
			rec.Add(eventProgressiveStarted, progressiveStarted{Step: step})
			return rec.speak(input, contract.CategoryInstruction, words)
		}
	}
	change := amendment{}
	if under, on := field.taxiwayUnder(input.World.Ownship); on {
		change.On = &under
	}
	return m.correctRoute(ctx, rec, state, input, field, deviationReported, destination, change)
}

// offRoute is an aircraft that has left its route for a named taxiway, or is
// going back along it. It is asked when the pilot has not said so themselves, so
// it wants the distance the watch wants: in a turn, an aircraft points along
// taxiways it is only crossing.
func (*Module) offRoute(field *diagram, state State, input contract.Input) bool {
	if !routeWatchable(state, input) {
		return false
	}
	watch, ownship := state.RouteWatch, input.World.Ownship
	if against, known := field.againstRoute(state.Taxi.Path, ownship); known {
		return against && !watch.TurningRound
	}
	_, on := field.taxiwayUnder(ownship)
	return on && watch.strayed(field.metersFromRoute(state.Taxi.Path, ownship))
}

// follows reports an aircraft on its route and going the right way along it,
// judged by the piece of taxiway it is on. One just past its turn is still
// within a few metres of the route, and is on another piece.
func (d *diagram) follows(path []string, ownship contract.AircraftState) bool {
	if under, on := d.taxiwayUnder(ownship); on {
		for i := 0; i+1 < len(path); i++ {
			if path[i] == under.From && path[i+1] == under.To {
				return true
			}
		}
		return false
	}
	against, known := d.againstRoute(path, ownship)
	return known && !against
}

// adoptPath makes the way the aircraft is going its route, without telling the
// pilot, because the taxiways are the ones it was given. The pavement and the
// lights follow it.
func (m *Module) adoptPath(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input, path []string) (contract.Outcome, bool, error) {
	instruction := *state.Taxi
	reservedTo := reserveUpTo(field, path, field.edgesAlong(path), field.nodes[instruction.DestinationNode],
		place{Label: instruction.Destination, Runway: instruction.DestinationRunway},
		field.holdPoints(path, field.nodes[instruction.DestinationNode], instruction.Flow))
	reservation, authoritative := m.reserveRoute(ctx, input, path, reservedTo)
	if authoritative && !reservation.Granted {
		// Somebody else has it. Held as any aircraft is, and not told it is off
		// its route, because it is not.
		outcome, err := m.holdRequest(ctx, rec, state, input, input.Flight.Callsign, taxiHeldForTraffic{
			Where: conflictsPlace(field, reservation.Conflicts), Why: "reserved", By: refusedBy(input, reservation.Conflicts),
			Conversation: TaxiConversation{
				Requested: true, Destination: destinationSlot(instruction), UpdatedAt: input.Since(),
			},
		}, nil)
		return outcome, true, err
	}
	m.releaseSuperseded(ctx, input, instruction.Path, path)
	instruction.Path = path
	instruction.setHolds(field.holdPoints(path, field.nodes[instruction.DestinationNode], instruction.Flow))
	adopted := pathAdopted{
		ID: instruction.ID, Path: path, Reserved: input.Since(), ReservedTo: reservedTo,
		Holds: instruction.holds(),
	}
	if instruction.Taxi != nil {
		element := taxiElement(field, instruction, runwaysOf(instruction.holds()))
		element.GiveWayAt = instruction.Taxi.GiveWayAt
		adopted.Taxi = &element
	}
	rec.Add(eventPathAdopted, adopted)
	outcome, err := rec.Silent("ground_path_follows_the_words_given")
	return outcome, true, err
}

// issuedIn is the taxi instruction an outcome gives.
func issuedIn(outcome contract.Outcome) (TaxiInstruction, bool) {
	for _, event := range outcome.Events {
		if event.Kind != eventTaxiIssued {
			continue
		}
		if payload, err := contract.DecodeEvent[taxiIssued](contract.RoleGround, event); err == nil {
			return payload.Instruction, true
		}
	}
	return TaxiInstruction{}, false
}

// holdsForTraffic is whether an outcome holds the aircraft where it is.
func holdsForTraffic(outcome contract.Outcome) bool {
	for _, event := range outcome.Events {
		if event.Kind == eventTaxiHeldForTraffic {
			return true
		}
	}
	return false
}

// taxiwayUnder is the named taxiway an aircraft is on and lined up with, as
// the segment under it in the direction the aircraft points.
//
// Nothing for an aircraft on a ramp, on pavement the field never named, or on
// scenery this diagram does not have: there the pilot picks the way (FAA JO
// 7110.65 3-7-2, nonmovement areas). Nothing on a runway either, which is not
// a taxiway to be on the wrong one of.
func (d *diagram) taxiwayUnder(ownship contract.AircraftState) (contract.SurfaceEdge, bool) {
	var best contract.SurfaceEdge
	nearest, found := joinedMeters, false
	for _, edge := range d.surface.Edges {
		if edge.OnRunway || strings.TrimSpace(edge.Taxiway) == "" {
			continue
		}
		from, to := d.nodes[edge.From], d.nodes[edge.To]
		meters := metersToSegment(ownship.LatitudeDeg, ownship.LongitudeDeg, from, to)
		if meters > nearest {
			continue
		}
		off := headingDifference(ownship.HeadingDeg, bearingBetween(from, to))
		switch {
		case off <= alongTaxiwayDeg:
			best, nearest, found = edge, meters, true
		case off >= 180-alongTaxiwayDeg:
			best, nearest, found = contract.SurfaceEdge{From: edge.To, To: edge.From, Taxiway: edge.Taxiway}, meters, true
		}
	}
	return best, found
}

// againstRoute reports an aircraft on its route and pointing back along it.
// Known is false for one that is on no leg. A route that runs both ways over
// one piece of pavement is being followed whichever way the aircraft points.
func (d *diagram) againstRoute(path []string, ownship contract.AircraftState) (against, known bool) {
	for i := 0; i+1 < len(path); i++ {
		from, fromKnown := d.nodes[path[i]]
		to, toKnown := d.nodes[path[i+1]]
		if !fromKnown || !toKnown ||
			metersToSegment(ownship.LatitudeDeg, ownship.LongitudeDeg, from, to) > joinedMeters {
			continue
		}
		known = true
		if headingDifference(ownship.HeadingDeg, bearingBetween(from, to)) <= wrongWayDeg {
			return false, true
		}
	}
	return known, known
}

// runwayAhead is the nearest runway an aircraft is taxiing toward and close to,
// leaving out one its route taxis along.
func (d *diagram) runwayAhead(ownship contract.AircraftState, path []string) (contract.Runway, float64, bool) {
	var best contract.Runway
	nearest, found := guardMeters, false
	for _, runway := range d.surface.Runways {
		meters, measured := metersFromRunway(runway, ownship)
		if !measured || meters > nearest || d.pathAlong(path, runway) {
			continue
		}
		if !closingOn(runway, ownship) {
			continue
		}
		best, nearest, found = runway, meters, true
	}
	return best, nearest, found
}

// metersPerDegree is a degree of latitude on the ground.
const metersPerDegree = 60 * 1852.0

// pathAlong reports a route that taxis along a runway's own pavement.
func (d *diagram) pathAlong(path []string, runway contract.Runway) bool {
	for i := 0; i+1 < len(path); i++ {
		for _, edge := range d.out[path[i]] {
			if edge.To == path[i+1] && edge.OnRunway && runway.Designates(edge.Taxiway) {
				return true
			}
		}
	}
	return false
}

// alongTheWords is the way on from here that still follows the instruction as
// it was said: every taxiway named from this one on, in order, to the same
// place, meeting the same hold short first. The planned path is only one way to
// drive those words, so an aircraft on another is not off its route.
//
// Taxiways the field never named are passed over, as the instruction passed
// over them. Runway pavement is not used.
func (d *diagram) alongTheWords(instruction TaxiInstruction, under contract.SurfaceEdge) ([]string, bool) {
	last := len(instruction.Route) - 1
	if last < 0 {
		return nil, false
	}
	queue := &wordsQueue{}
	previous := map[wordsStep]wordsStep{}
	best := map[wordsStep]float64{}
	for i, name := range instruction.Route {
		if sameTaxiway(name, under.Taxiway) {
			step := wordsStep{at: under.To, from: under.From, word: i}
			best[step] = 0
			heap.Push(queue, wordsCost{step, 0})
		}
	}
	for queue.Len() > 0 {
		current := heap.Pop(queue).(wordsCost)
		if current.meters > best[current.step] {
			continue
		}
		if current.step.at == instruction.DestinationNode && current.step.word == last {
			path := []string{current.step.at}
			for step := current.step; ; {
				path = append([]string{step.from}, path...)
				before, more := previous[step]
				if !more {
					break
				}
				step = before
			}
			_, open := d.openEntry(geo.Point{}, path, d.nodes[instruction.DestinationNode])
			return path, !open && d.meetsTheSameHold(instruction, path)
		}
		for _, edge := range d.out[current.step.at] {
			if edge.To == current.step.from || edge.OnRunway {
				continue
			}
			word := current.step.word
			switch {
			case strings.TrimSpace(edge.Taxiway) == "", sameTaxiway(edge.Taxiway, instruction.Route[word]):
			case word < last && sameTaxiway(edge.Taxiway, instruction.Route[word+1]):
				word++
			default:
				continue
			}
			next := wordsStep{at: edge.To, from: current.step.at, word: word}
			node := d.nodes[current.step.at]
			nodePosition := node.Position()
			to := d.nodes[edge.To]
			meters := current.meters + nodePosition.SurfaceMeters(to.Position())
			if known, seen := best[next]; seen && known <= meters {
				continue
			}
			best[next], previous[next] = meters, current.step
			heap.Push(queue, wordsCost{next, meters})
		}
	}
	return nil, false
}

// edgesAlong is a path of places as the pavement between them.
func (d *diagram) edgesAlong(path []string) []contract.SurfaceEdge {
	edges := make([]contract.SurfaceEdge, 0, len(path))
	for i := 0; i+1 < len(path); i++ {
		taxiway, _ := d.taxiwayBetween(path[i], path[i+1])
		edges = append(edges, contract.SurfaceEdge{From: path[i], To: path[i+1], Taxiway: taxiway})
	}
	return edges
}

// meetsTheSameHold reports a way that stops where the instruction said to, at
// every runway it goes over.
func (d *diagram) meetsTheSameHold(instruction TaxiInstruction, path []string) bool {
	return sameRunways(d, d.holdPoints(path, d.nodes[instruction.DestinationNode], instruction.Flow), instruction.holds())
}

func sameTaxiway(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

// wordsStep is an aircraft at a place, having come from another, with the
// taxiways of its instruction followed as far as one of them.
type wordsStep struct {
	at, from string
	word     int
}

type wordsCost struct {
	step   wordsStep
	meters float64
}

// wordsQueue is the steps still to look at, nearest first. Ties go by name, so
// one aircraft in one place always gets one answer.
type wordsQueue []wordsCost

func (q *wordsQueue) Len() int      { return len(*q) }
func (q *wordsQueue) Swap(i, j int) { (*q)[i], (*q)[j] = (*q)[j], (*q)[i] }
func (q *wordsQueue) Less(i, j int) bool {
	a, b := (*q)[i], (*q)[j]
	if a.meters != b.meters {
		return a.meters < b.meters
	}
	if a.step.at != b.step.at {
		return a.step.at < b.step.at
	}
	return a.step.from < b.step.from
}
func (q *wordsQueue) Push(x any) { *q = append(*q, x.(wordsCost)) }
func (q *wordsQueue) Pop() any {
	old := *q
	last := old[len(old)-1]
	*q = old[:len(old)-1]
	return last
}
