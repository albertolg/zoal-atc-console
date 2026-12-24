package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// departure is an aircraft asking for the runway.
//
// Two questions are asked before anything is said, and they are different
// questions with different answers. Surveillance says what is on the pavement;
// the runway authority says whether it has already been given to somebody. A
// runway can be visibly clear and still belong to an aircraft that was cleared
// onto it seconds ago and has not started rolling.
func (m *Module) departure(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if ownship, at := input.World.Ownship, input.World.Ownship.Position(); at.Usable() && !ownship.OnGround {
		// Nobody in the air is asking for a takeoff. Into Ottawa, "Ottawa
		// Tower, Air Canada 21, ANF for runway 25" — on final at 1,350 feet and
		// 125 knots, handed over by Approach — was judged a departure request,
		// answered "line up and wait", and then sent to Departure as if it had
		// rolled (T25). Whatever the words sounded like, an airborne aircraft
		// calling Tower is an arrival, and arrival() still sends this
		// position's own departure on. An aircraft with no reported position
		// is not known to be airborne, and is left to the request it made.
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
		// At one runway and asking for another. Lent here to cross the one it
		// is at, the crossing is the answer, with the correction in front of
		// it; otherwise the correction alone, and no runway (T33).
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
	// from that runway, whatever the words sounded like.
	//
	// A replay of a real CYYZ flight had Tower say "cross runway one five
	// left", and then — to a pilot reporting "hold short of runway 15L, traffic
	// on the runway" — "runway one five left, cleared for takeoff", to an
	// aeroplane departing 05. The judge read a runway and a hold short as a
	// departure request, and nothing here asked whether that runway was the one
	// the aircraft was only crossing. Model judgement extracts meaning; it does
	// not get to turn a crossing into a takeoff, so the pavement decides.
	if state.Crossing != nil {
		// The physical runway, not the pavement key: at a field with
		// parallels "15/33" is both 15L/33R and 15R/33L, and a pilot ready for
		// 33L after crossing 33R was told "cross runway three three right"
		// four times instead of being given their runway (T6).
		if crossing, known := runwayFor(surface, State{}, state.Crossing.Runway, ""); known &&
			strings.EqualFold(crossing.runway.Name(), on.runway.Name()) {
			if state.Crossing.Issued == "" {
				return m.cross(ctx, rec, state, input, judged.Slot("runway"))
			}
			// They already have the crossing, and it is the right answer.
			return rec.instruct(input, contract.CategoryClearance, state.Crossing.Words(), state.Crossing.elements(),
				readbacks.Arm(state.Crossing.Issued, input.Since()))
		}
	}
	if standing := state.Clearance; standing != nil && standing.Kind == ClearanceTakeoff &&
		samePavement(standing.Pavement, on.name) {
		// They already have it and are asking again. The clearance they hold is
		// the right answer; a second one is not.
		return rec.instruct(input, contract.CategoryClearance, standing.Words(), standing.elements(),
			readbacks.Arm(standing.ID, input.Since()))
	}

	if arriving, meters, inbound := departureFinal(on, input); inbound {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "traffic_on_final", HeldBy: arriving.Callsign,
		})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "traffic_on_final"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, finalWords(meters)), holdShort(on.spoken))
	}
	if ahead, queued := queuedBehind(on, input); queued {
		rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "departure_ahead", HeldBy: ahead.Callsign})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "departure_ahead"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, reasonTrafficDeparting), holdShort(on.spoken))
	}
	if track, busy := m.occupant(ctx, on.runway, input); busy {
		if rolling(track) || linedUpToDepart(on, track) || clearingDownfield(on, track) {
			// The runway is a departure's, lined up or on its roll or just
			// lifting off, and this one can be on the pavement behind it ready
			// to go. Out of Montreal AC21 called ready behind a DH8D lined up
			// on 24L and heard "hold short of runway two four left, traffic on
			// the runway" and, three seconds later as the DH8D began to roll,
			// "line up and wait": the first was never the instruction.
			// Into Ottawa it was an A330 that had landed on 25 turning off two
			// kilometres down the runway: "hold short, traffic on the runway",
			// and the takeoff clearance four milliseconds later (T26).
			return m.lineUp(ctx, rec, state, input, on, track.Callsign)
		}
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "occupied", HeldBy: track.Callsign,
		})
		rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "occupied"})
		return rec.instruct(input, contract.CategoryInstruction,
			holdShortWords(callsign, on.spoken, reasonTrafficOnRunway), holdShort(on.spoken))
	}
	// A departure ahead on the same course is one this aircraft could close on
	// once both are airborne, and the tower's answer is a heading that diverges
	// from it (FAA JO 7110.65 5-8-3), which is also what lets this one go a
	// mile behind it rather than three.
	initial, _ := m.divergingHeading(ctx, input, on)
	if leader, behind := m.wakeAhead(ctx, input, on, initial); behind {
		// The runway is free and the departure in front is not far enough
		// ahead for this one's wake turbulence minimum. On the runway behind
		// it is where the next one waits.
		return m.lineUp(ctx, rec, state, input, on, leader.Callsign)
	}
	if outcome, held, err := m.holdForRelease(ctx, rec, state, input, on); held || err != nil {
		return outcome, err
	}
	if _, claimed := m.takeSpot(ctx, input, on.spoken); !claimed {
		// Another departure is lined up and waiting, or an arrival is cleared
		// to land: either goes first, and this one rolls through the spot.
		return m.lineUp(ctx, rec, state, input, on, "")
	}
	standing, taken, reason := m.take(ctx, input, on, purposeDeparture, departureHold)
	if !taken {
		if standing.FlightID != "" && standing.Purpose == purposeDeparture {
			// Given to a departure ahead of this one, which has not rolled
			// yet or is still on it.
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
	// Rolling, it is no longer waiting: the next departure may line up.
	m.giveSpot(ctx, input, on.spoken)
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: ClearanceTakeoff,
		Runway: on.spoken, Pavement: on.name,
		Initial: initial,
		Phrase:  contract.PhraseOf(takeoffWords(input.Flight.Callsign, departingFrom(state, on), m.wind(ctx, input), initial)),
	}
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// lineUp puts a departure on the runway behind the one still using it.
//
// Line up and wait (FAA JO 7110.65 3-9-4) is for a departure that will be
// cleared shortly: the aircraft ahead is rolling or about to, and this one
// waits on the pavement rather than at the line so it can go the moment the
// runway is free. Never in front of an arrival — traffic on final is held short
// before this is reached — and the runway is not reserved by it: the takeoff
// clearance that follows is, when the aircraft ahead gives it back.
//
// The place it waits is reserved, though (contract.LineUpSpot): two
// departures at one hold line, each decided for its own flight, were both told
// to line up at KLAX within a second (#1229). The second is held short until
// the first is cleared for takeoff and gives the spot back.
//
// Nor in front of one about to be: an arrival inside landingClearanceMeters of
// the end it departs from would reach the three miles that hold a departure on
// the runway (departureFinal) before the one ahead is gone, and then one of
// them has to give way — the arrival, sent around for traffic on the runway.
// Into Van Nuys EJA984, N269ZR and EJA873 were each sent around that way from
// 16R. The departure holds short instead and goes between arrivals.
//
// A departure this position has already held short of this runway is not told
// so again by every report while it waits. Into Van Nuys PFT318 and PXT578
// were each told "hold short of runway one six right, traffic departing" every
// two seconds, 125 times between them. A pilot who asks is still answered.
func (m *Module) lineUp(ctx context.Context, rec *recorder, state State, input contract.Input, on pavement, behind string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	standingLineUp := state.Clearance != nil && state.Clearance.Kind == ClearanceLineUp &&
		samePavement(state.Clearance.Pavement, on.name)
	toldToHold := state.HeldShort != nil && samePavement(state.HeldShort.Pavement, on.name) &&
		input.Kind != contract.InputPilotTranscript
	if !standingLineUp {
		if arriving, meters, inbound := arrivalToDepartureEnd(on, input, landingClearanceMeters); inbound {
			if toldToHold {
				return rec.Silent("tower_held_departure_traffic_on_final")
			}
			rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "traffic_on_final", HeldBy: arriving.Callsign})
			rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: "traffic_on_final"})
			return rec.instruct(input, contract.CategoryInstruction,
				holdShortWords(callsign, on.spoken, finalWords(meters)), holdShort(on.spoken))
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
		standing := state.Clearance
		return rec.instruct(input, contract.CategoryClearance, standing.Words(), standing.elements(),
			readbacks.Arm(standing.ID, input.Since()))
	}
	rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: "line_up_and_wait", HeldBy: behind})
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: ClearanceLineUp,
		Runway: on.spoken, Pavement: on.name,
		Phrase: contract.PhraseOf(lineUpWords(input.Flight.Callsign, departingFrom(state, on))),
	}
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// departingFrom is the runway a departure is cleared on, with the intersection
// when the pilot asked Ground for one and it is this runway: "runway one five
// left at Kilo, cleared for takeoff" (FAA JO 7110.65 3-9-10; 3-9-4 for line up
// and wait). A full-length departure is the runway alone, and nothing here
// decides an intersection: only a pilot asking Ground for one makes it.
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

// linedUpToDepart is an aircraft at the departure end of the direction this
// one is departing, moving down the runway: the departure ahead starting its
// takeoff, before it is fast enough to count as rolling. Out of Montreal the
// DH8D ahead of AC21 was at 2 knots on 222°, the direction of 24L, when AC21
// called ready, and 29 knots three seconds later. An arrival on the same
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
// rolling out or turning off. Line up and wait is for exactly that — a
// departure whose takeoff clearance cannot be issued yet because of traffic
// (FAA JO 7110.65 3-9-4) — and the takeoff clearance follows once the runway
// is free. Into Ottawa AC889, an A330 that had landed on 25, was turning off
// at 7 knots two kilometres from the 25 threshold when AC21 called ready, and
// was told to hold short (T26).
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
		// Near this end, or behind it: where this aircraft would be.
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
