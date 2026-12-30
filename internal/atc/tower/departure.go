package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// departure is an aircraft asking for the runway. Surveillance says what is on
// the pavement; the runway authority says whether it has already been given to
// somebody. Both are asked, because a runway can be visibly clear and still
// belong to an aircraft that was cleared onto it and has not started rolling.
func (m *Module) departure(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if ownship, at := input.World.Ownship, input.World.Ownship.Position(); at.Usable() && !ownship.OnGround {
		// An airborne aircraft calling Tower is an arrival, whatever the words
		// sounded like, and arrival still sends this position's own departure
		// on. An aircraft with no reported position is not known to be
		// airborne, and is left to the request it made.
		return m.arrival(ctx, rec, state, input, judged)
	}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.noField(input, issue)
	}
	spoken, inUse := judged.Slot("runway"), m.inUseFor(ctx, input, true)
	if spoken == "" && state.ExpectedRunway == "" {
		if end, elsewhere := endHeldAt(surface, input.World.Ownship, inUse); elsewhere {
			spoken = end
		}
	}
	on, resolved := runwayFor(surface, state, spoken, inUse)
	if !resolved {
		return rec.speak(input, contract.CategoryAdvisory, sayRunwayWords(callsign))
	}
	if actual, wrong := misplaced(surface, input.World.Ownship, judged.Slot("runway")); wrong {
		// At one runway and asking for another. If it was lent here to cross
		// the runway it is at, the answer is the crossing with the correction
		// in front; otherwise it is the correction alone.
		if state.Crossing != nil && state.Crossing.Issued == "" {
			if crossing, known := runwayFor(surface, State{}, state.Crossing.Runway, ""); known &&
				strings.EqualFold(crossing.runway.Name(), actual.runway.Name()) {
				return m.cross(ctx, rec, state, input, judged.Slot("runway"))
			}
		}
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "not_at_this_runway"})
		return rec.speak(input, contract.CategoryInstruction,
			notThatRunwayWords(callsign, actual.spoken, judged.Slot("runway")))
	}
	// An aircraft this position is putting across a runway is never departing
	// from that runway. A report of holding short can be judged a departure
	// request, so the pavement decides, not the words.
	if state.Crossing != nil {
		// The physical runway, not the pavement key: at a field with parallels
		// "15/33" is both 15L/33R and 15R/33L, and an aircraft that crosses one
		// may depart from the other.
		if crossing, known := runwayFor(surface, State{}, state.Crossing.Runway, ""); known &&
			strings.EqualFold(crossing.runway.Name(), on.runway.Name()) {
			if state.Crossing.Issued == "" {
				return m.cross(ctx, rec, state, input, judged.Slot("runway"))
			}
			// The crossing is already issued, so it is said again.
			rec.Add(eventCrossingRepeated, crossingRepeated{ID: input.TransmissionID()})
			out, err := rec.instruct(input, contract.CategoryClearance, state.Crossing.Words(), state.Crossing.elements(),
				readbacks.Arm(state.Crossing.Issued, input.Since()))
			return saidWhileHeld(out, state.Crossing.HoldUntil), err
		}
	}
	if standing := state.Clearance; standing != nil && standing.Kind == ClearanceTakeoff &&
		samePavement(standing.Pavement, on.name) {
		// They already have the clearance and are asking again: it is repeated,
		// not issued a second time.
		return rec.repeatClearance(input, *standing)
	}

	if owed := state.GaveWay.owed(); owed != nil && samePavement(owed.Pavement, on.name) && owed.stillWanted(input) {
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "emergency_traffic", HeldBy: owed.For})
		return rec.instruct(input, contract.CategoryInstruction, holdForEmergencyWords(callsign, false),
			[]contract.Element{contract.Actionless(contract.ElementHoldPosition)})
	}
	if arriving, meters, inbound := departureFinal(on, m.departingHere(ctx, surface, on, input)); inbound {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "traffic_on_final", HeldBy: arriving.Callsign,
		})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "traffic_on_final"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, finalWords(meters)), holdShort(on.spoken))
	}
	ahead, queued := aheadInLine(surface, on, input)
	if !queued {
		ahead, queued = besideItsWayStill(surface, on, state.HeldShort, input)
	}
	if queued {
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "departure_ahead", HeldBy: ahead.Callsign})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "departure_ahead"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, reasonTrafficDeparting), holdShort(on.spoken))
	}
	if notAtTheLineYet(surface, on, input.World.Ownship) {
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "not_at_the_end_yet"})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "not_at_the_end_yet"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, nil), holdShort(on.spoken))
	}
	if track, busy := m.occupant(ctx, on.runway, input); busy {
		if rolling(track) || linedUpToDepart(on, track) || clearingDownfield(on, track) {
			// The runway is a departure's, lined up, on its roll or just
			// lifting off, or an arrival's that is leaving it well downfield.
			// This one can wait on the pavement behind it.
			return m.lineUp(ctx, rec, state, input, on, track.Callsign)
		}
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "occupied", HeldBy: track.Callsign,
		})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "occupied"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, reasonTrafficOnRunway), holdShort(on.spoken))
	}
	if track, unsure := m.notSeenLately(ctx, surface, on, input, purposeDeparture); unsure {
		return holdForUnseen(rec, input, on, track)
	}
	// A departure ahead on the same course is one this aircraft could close on
	// once both are airborne. A diverging heading (FAA JO 7110.65 5-8-3)
	// prevents that, and also reduces the distance needed between them from
	// three miles to one.
	initial, _ := m.divergingHeading(ctx, input, on)
	if leader, behind := m.wakeAhead(ctx, input, on, initial); behind {
		// The runway is free, but the departure ahead is not yet far enough
		// away for this one's wake turbulence minimum. It waits on the runway.
		return m.lineUp(ctx, rec, state, input, on, leader.Callsign)
	}
	if arrival, beside := m.arrivalBeside(ctx, input, surface, on, secondsToRoll(on, input.World.Ownship)); beside {
		return m.lineUp(ctx, rec, state, input, on, arrival.Callsign)
	}
	if outcome, held, err := m.holdForCrossing(ctx, rec, state, input, on); held || err != nil {
		return outcome, err
	}
	if outcome, held, err := m.holdForRelease(ctx, rec, state, input, on); held || err != nil {
		return outcome, err
	}
	if _, claimed := m.takeSpot(ctx, input, on.spoken); !claimed {
		// Another departure is lined up and waiting, or an arrival is cleared
		// to land: either goes first, and this one rolls through the spot.
		return m.lineUp(ctx, rec, state, input, on, "")
	}
	standing, taken, reason := m.takeForDeparture(ctx, input, surface, on, initial)
	if !taken {
		if standing.FlightID != "" && standing.Purpose == purposeDeparture {
			// Given to a departure ahead of this one that has not finished with
			// it.
			return m.lineUp(ctx, rec, state, input, on, standing.FlightID)
		}
		m.giveSpot(ctx, input, on.spoken)
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reason, HeldBy: standing.FlightID,
		})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: reason})
		var spoken contract.Words
		if standing.FlightID != "" {
			spoken = spokenReason(standing.Purpose)
		}
		return rec.instruct(input, contract.CategoryInstruction, holdShortWords(callsign, on.spoken, spoken), holdShort(on.spoken))
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeDeparture})
	return m.clearForTakeoff(ctx, rec, state, input, on, initial)
}

// clearForTakeoff is the takeoff clearance, once the runway is this aircraft's.
func (m *Module) clearForTakeoff(ctx context.Context, rec *recorder, state State, input contract.Input, on pavement, initial initialHeading) (contract.Outcome, error) {
	if meters, measurable := metersFromRunway(on.runway, input.World.Ownship); measurable {
		m.spotUntilEntered(ctx, input, on, meters)
	}
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: ClearanceTakeoff,
		Runway: on.spoken, Pavement: on.name,
		Initial: initial,
		Phrase:  contract.PhraseOf(takeoffWords(input.Flight.Callsign, departingFrom(state, on), m.wind(ctx, input), initial)),
	}
	return rec.giveClearance(input, clearance)
}

// lineUp puts a departure on the runway behind the one still using it.
//
// Line up and wait (FAA JO 7110.65 3-9-4) is for a departure that will be
// cleared shortly. It does not reserve the runway: the takeoff clearance that
// follows does, when the aircraft ahead gives the runway back. It does reserve
// the place it waits (contract.LineUpSpot), because two departures at one hold
// line are decided separately and both could otherwise be told to line up. The
// second is held short until the first is cleared for takeoff.
//
// A departure is not lined up in front of an arrival inside
// landingClearanceMeters of its end of the runway. That arrival would come
// within the distance that holds the departure on the runway (departureFinal)
// before the aircraft ahead is gone, and would have to be sent around. The
// departure holds short instead.
//
// A departure already held short of this runway is not told so again each time
// it is reconsidered. A pilot who asks is still answered.
func (m *Module) lineUp(ctx context.Context, rec *recorder, state State, input contract.Input, on pavement, behind string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	standingLineUp := state.Clearance != nil && state.Clearance.Kind == ClearanceLineUp &&
		samePavement(state.Clearance.Pavement, on.name)
	toldToHold := state.HeldShort != nil && samePavement(state.HeldShort.Pavement, on.name) &&
		input.Kind != contract.InputPilotTranscript
	if cancelled := state.HeldShort.cancelled(); cancelled != nil && cancelled.Kind == ClearanceTakeoff {
		// The next instruction onto the runway after a cancelled takeoff is a
		// takeoff clearance: "line up" could be taken for the first one again.
		m.keepPlace(ctx, input, on)
		if toldToHold {
			return rec.Silent("tower_held_departure_takeoff_cancelled")
		}
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: reasonNoLineUpAfterCancelledTakeoff, HeldBy: behind})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: reasonNoLineUpAfterCancelledTakeoff})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, reasonTrafficDeparting), holdShort(on.spoken))
	}
	if !standingLineUp {
		if outcome, held, err := m.holdForCrossing(ctx, rec, state, input, on); held || err != nil {
			return outcome, err
		}
		landing := input
		surface, issue := m.field(ctx, input)
		if issue == "" {
			landing = m.departingHere(ctx, surface, on, input)
		}
		if arriving, meters, inbound := arrivalToDepartureEnd(on, landing, landingClearanceMeters); inbound {
			if toldToHold {
				return rec.Silent("tower_held_departure_traffic_on_final")
			}
			rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "traffic_on_final", HeldBy: arriving.Callsign})
			rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "traffic_on_final"})
			return rec.instruct(input, contract.CategoryInstruction,
				holdShortWords(callsign, on.spoken, finalWords(meters)), holdShort(on.spoken))
		}
		if track, unsure := m.notSeenLately(ctx, surface, on, input, purposeLineUp); unsure {
			if toldToHold {
				return rec.Silent("tower_held_departure_traffic_not_seen_lately")
			}
			return holdForUnseen(rec, input, on, track)
		}
	}
	if standing, taken := m.takeSpot(ctx, input, on.spoken); !taken {
		if toldToHold {
			return rec.Silent("tower_held_departure_line_up_spot_held")
		}
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "line_up_spot_held", HeldBy: standing.FlightID})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "line_up_spot_held"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, spokenReason(standing.Purpose)), holdShort(on.spoken))
	}
	if standingLineUp {
		return rec.repeatClearance(input, *state.Clearance)
	}
	rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "line_up_and_wait", HeldBy: behind})
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: ClearanceLineUp,
		Runway: on.spoken, Pavement: on.name,
		Phrase: contract.PhraseOf(lineUpWords(input.Flight.Callsign, departingFrom(state, on))),
	}
	return rec.giveClearance(input, clearance)
}

// departingFrom is the runway a departure is cleared on, with the intersection
// when the pilot asked Ground for one and it is this runway: "runway one five
// left at Kilo, cleared for takeoff" (FAA JO 7110.65 3-9-10; 3-9-4 for line up
// and wait). A full-length departure is the runway alone.
func departingFrom(state State, on pavement) string {
	if state.ExpectedIntersection == "" || !samePavement(state.ExpectedRunway, on.spoken) {
		return on.spoken
	}
	return on.spoken + " at " + state.ExpectedIntersection
}

// sameRunwayOrNone reports a runway the pilot named that is the clearance's,
// or no runway named at all.
func sameRunwayOrNone(cleared, said string) bool {
	said = strings.TrimSpace(said)
	return said == "" || contract.NormalizeRunway(said) == contract.NormalizeRunway(cleared)
}

// departureEnd is the threshold this departure starts from and the direction
// it rolls in.
func departureEnd(on pavement) (contract.RunwayEnd, float64, bool) {
	var from, to *contract.RunwayEnd
	for i := range on.runway.Ends {
		end := &on.runway.Ends[i]
		if contract.NormalizeRunway(end.Ident) == contract.NormalizeRunway(on.spoken) {
			from = end
		} else {
			to = end
		}
	}
	if from == nil || to == nil {
		return contract.RunwayEnd{}, 0, false
	}
	fromPosition := from.Position()
	east, north := fromPosition.OffsetMeters(to.Position())
	return *from, math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360), true
}

// linedUpToDepart is an aircraft at the departure end of the direction this one
// is departing, moving down the runway: the departure ahead starting its
// takeoff, before it is fast enough to count as rolling. An arrival on the same
// runway is rolling out toward the far end, not starting from this one.
func linedUpToDepart(on pavement, track contract.Track) bool {
	if track.Motion != contract.MotionMoving {
		return false
	}
	from, heading, ok := departureEnd(on)
	if !ok {
		return false
	}
	fromPosition := from.Position()
	east, north := fromPosition.OffsetMeters(track.Position())
	if math.Hypot(east, north) > linedUpMeters {
		return false
	}
	return angleBetween(track.GroundTrackDeg, heading) <= linedUpDeg
}

const (
	// linedUpMeters is how far down the runway from the threshold a departure
	// starting its takeoff can be.
	linedUpMeters = 600.0
	// linedUpDeg is how nearly it has to be travelling down the runway.
	linedUpDeg = 30.0
)

// clearingDownfield is an aircraft on the ground well down the runway from
// where this one lines up, and moving anywhere but back toward it: an arrival
// rolling out or turning off. Line up and wait is for a departure whose takeoff
// clearance cannot be issued yet because of traffic (FAA JO 7110.65 3-9-4), so
// it applies here.
func clearingDownfield(on pavement, track contract.Track) bool {
	if !track.OnGround || track.Motion != contract.MotionMoving {
		return false
	}
	from, heading, ok := departureEnd(on)
	if !ok {
		return false
	}
	fromPosition := from.Position()
	east, north := fromPosition.OffsetMeters(track.Position())
	radians := heading * math.Pi / 180
	if east*math.Sin(radians)+north*math.Cos(radians) <= linedUpMeters {
		// Near this end or behind it, where this aircraft would line up.
		return false
	}
	return angleBetween(track.GroundTrackDeg, heading) < comingBackDeg
}

// comingBackDeg is the track, measured from the departure direction, beyond
// which an aircraft is coming back toward this end rather than leaving it.
const comingBackDeg = 120.0

// rolling is a track going somewhere fast along the runway: a departure on
// its roll. An aircraft stopped or taxiing on the pavement is not something
// to line up behind.
func rolling(track contract.Track) bool {
	return track.Motion == contract.MotionMoving && track.GroundspeedKts >= rollingKts
}

// rollingKts is faster than anything taxis and slower than any rotation.
const rollingKts = 40
