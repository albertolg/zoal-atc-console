package tower

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// wantsToCross reports that an aircraft lent here for a crossing has said
// something that means "I am ready". It is broad because it is only asked of an
// aircraft Ground handed over to cross: checking in, reporting holding short
// and asking outright all mean the same there. Acts that mean something else,
// such as a go-around or a readback, are left out.
func wantsToCross(said intent) bool {
	switch said {
	case intentContact, intentDepartureRequest, intentCrossingRequest, intentInboundReport,
		intentOffProcedure, intentUnknown:
		return true
	default:
		return false
	}
}

// cross puts an aircraft over this position's own runway: it checks that the
// runway is free, takes it, and says the crossing itself.
func (m *Module) cross(ctx context.Context, rec *recorder, state State, input contract.Input, said string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	crossing := *state.Crossing

	surface, issue := m.field(ctx, input)
	if issue != "" {
		rec.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: issue})
		return rec.speak(input, contract.CategoryAdvisory, standByWords(callsign))
	}
	on, resolved := runwayFor(surface, State{}, crossing.Runway, "")
	if !resolved {
		return rec.speak(input, contract.CategoryAdvisory, standByWords(callsign))
	}

	if refusal, refused := m.crossingRefusal(ctx, rec, input, surface, on, crossing); refused {
		rec.Add(eventCrossingHeld, crossingHeld{
			Runway: on.spoken, Reason: refusal.reason, At: placeOf(input.World.Ownship),
		})
		m.waitForATurn(ctx, rec, input, surface, on, crossing, refusal)
		m.workTheWay(rec, input, on, crossing, refusal)
		m.noteReadyToCross(ctx, input, on, crossing, refusal)
		return rec.speak(input, contract.CategoryInstruction, crossingUnavailableWords(callsign, on.spoken, refusal.words))
	}
	return m.issueCrossing(rec, input, surface, on, crossing, said)
}

// refusal is why a runway cannot be crossed now, and how that is said.
type refusal struct {
	reason string
	words  contract.Words
}

// crossingRefusal asks what a crossing needs answered and takes the runway if
// nothing prevents it. Surveillance says what is on the pavement and on final,
// and whether another aircraft is ahead in the line, the surface says whether
// there is room on the other side, and the authority says whether the runway has
// already been given away: one can be visibly clear and belong to an aircraft
// cleared onto it seconds ago (7110.65 3-9-6, 3-10-3).
func (m *Module) crossingRefusal(ctx context.Context, rec *recorder, input contract.Input, surface contract.Surface, on pavement, crossing Crossing) (refusal, bool) {
	if track, busy := m.occupant(ctx, on.runway, input); busy {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "occupied", HeldBy: track.Callsign,
		})
		return refusal{reason: "occupied", words: reasonTrafficOnRunway}, true
	}
	if arriving, meters, inbound := arrivalBeforeAcross(surface, on, byNow(on, m.landingHere(ctx, surface, on, input)), crossing); inbound {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "traffic_on_final", HeldBy: arriving.Callsign,
		})
		return refusal{reason: "traffic_on_final", words: finalWords(meters)}, true
	}
	if track, unsure := m.notSeenLately(ctx, surface, on, input, purposeCrossing); unsure {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reasonNotSeenLately, HeldBy: track.Callsign,
		})
		return refusal{reason: reasonNotSeenLately}, true
	}
	// One that has moved on from where it was cleared was first there, and those
	// nearer the runway now are the ones behind it.
	if track, queued := queuedToCross(surface, on, inThisLine(surface, on, input)); queued && !startedOff(crossing, input.World.Ownship) {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "behind_another", HeldBy: track.Callsign,
		})
		// The one ahead may be departing or crossing, so no reason is said.
		return refusal{reason: "behind_another"}, true
	}
	if track, first := m.firstAtTheSameLine(ctx, surface, on, input, crossing); first {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "behind_another", HeldBy: track.Callsign,
		})
		return refusal{reason: "behind_another"}, true
	}
	if track, standing := inTheWayBeyond(surface, on, input, crossing); standing {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "no_room_beyond", HeldBy: track.Callsign,
		})
		if crossing.Passing != nil {
			// "On the far side" would be of a runway it does not cross.
			return refusal{reason: "no_room_beyond"}, true
		}
		return refusal{reason: "no_room_beyond", words: reasonTrafficBeyond}, true
	}
	// One that stays on this side has no use for the other.
	if track, coming := comingToTheFarLine(surface, on, input); coming && crossing.Passing == nil && !startedOff(crossing, input.World.Ownship) {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "traffic_coming_beyond", HeldBy: track.Callsign,
		})
		return refusal{reason: "traffic_coming_beyond", words: reasonTrafficBeyond}, true
	}
	// Last, so that Ground is asked for it only when the crossing could be given.
	if !crossing.hasTheWay() {
		return refusal{reason: reasonWayGivenBack}, true
	}
	standing, taken, reason := m.take(ctx, input, on, purposeCrossing, crossingHold)
	if !taken {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reason, HeldBy: standing.FlightID,
		})
		return refusal{reason: reason, words: spokenReason(standing.Purpose)}, true
	}
	m.forget(ctx, input, recordCrossingTurn, on.name)
	m.forget(ctx, input, recordCrossingReady, on.name)
	return refusal{}, false
}

// issueCrossing says the crossing. The runway has already been taken for it.
func (m *Module) issueCrossing(rec *recorder, input contract.Input, surface contract.Surface, on pavement, crossing Crossing, said string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	words := crossWords(callsign, on.spoken)
	next := departingBeyond(surface, on, crossing, input.World.Ownship)
	if crossing.Passing != nil {
		words, next = passWords(callsign, on.spoken), ""
	}
	if next != "" {
		words = crossHoldShortWords(callsign, on.spoken, next)
	}
	if actual, wrong := misplaced(surface, input.World.Ownship, said); wrong &&
		strings.EqualFold(actual.runway.Name(), on.runway.Name()) {
		// Reported at another runway: the correction goes in front.
		words = correctedWords(callsign, on.spoken, words)
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeCrossing})
	meters, _ := metersFromRunway(on.runway, input.World.Ownship)
	rec.Add(eventCrossingIssued, crossingIssued{
		Runway: on.spoken, ID: input.TransmissionID(), Phrase: contract.PhraseOf(words), HoldShort: next, Meters: meters,
		Side:    sideOf(on.runway, input.World.Ownship.Position()),
		PastEnd: pastTheEnd(on.runway, input.World.Ownship), At: placeOf(input.World.Ownship),
		HoldUntil: input.Since().Add(crossingHold), SaidAt: input.Since(),
	})
	out, err := rec.instruct(input, contract.CategoryClearance, words, (&Crossing{Runway: on.spoken, HoldShort: next}).elements(),
		readbacks.Arm(input.TransmissionID(), input.Since()))
	return saidWhileHeld(out, input.Since().Add(crossingHold)), err
}

// Crossing to depart from the next runway.
//
// Where the runway a crossing aircraft is taxiing to is the next one along, the
// crossing clearance ends at that runway's hold line and Tower keeps the
// aircraft to depart. Sending it back to Ground would cost two frequency
// changes for an aircraft already at its departure runway.

// adjacentRunwayMeters is how close the departure runway's threshold must be to
// an aircraft at the crossing for the crossing to end at its hold line. It is
// measured to the threshold and not to the pavement: crossing at midfield puts
// a parallel's pavement near and its departure end a long taxi away, and that
// taxi is Ground's. It applies to parallels, within parallelDeg. An
// intersecting runway is near the crossing wherever it is departed from, and is
// measured to its hold line instead (holdLineBeyond).
const (
	adjacentRunwayMeters = 800.0
	parallelDeg          = 30.0
	// fullLengthMeters is how much farther from the threshold than the nearest hold
	// line another can be and still be for a full-length departure. Ground picks
	// among the same ones.
	fullLengthMeters = 150.0
)

// departingBeyond is the spoken name of the runway the crossing aircraft is
// taxiing to, where that is a different runway close enough beyond this one
// that the crossing ends at its hold line. Empty otherwise.
func departingBeyond(surface contract.Surface, crossing pavement, lent Crossing, ownship contract.AircraftState) string {
	next, toARunway := runwayTaxiedTo(surface, lent)
	if !toARunway || next.name == crossing.name || anotherFollows(surface, crossing, next, lent, ownship) {
		return ""
	}
	if !parallel(crossing, next) {
		// An intersecting runway is judged by its hold line, just the other
		// side. An intersection departure is held at a line that cannot be told
		// from the others here, so it goes back to Ground.
		if strings.TrimSpace(lent.Intersection) == "" && holdLineBeyond(surface, crossing, next, ownship) {
			return next.spoken
		}
		return ""
	}
	threshold, _, found := ends(next)
	ownshipPosition := ownship.Position()
	if !found || !ownshipPosition.Usable() {
		return ""
	}
	thresholdPosition := threshold.Position()
	east, north := thresholdPosition.OffsetMeters(ownship.Position())
	if math.Hypot(east, north) > adjacentRunwayMeters {
		return ""
	}
	return next.spoken
}

// runwayTaxiedTo is the runway Ground is taxiing the crossing aircraft to. False
// for one going to a stand, or where Ground did not say.
//
// Ground writes a runway as the field publishes that end, and a stand by its
// published name. So the whole name has to match: FindRunway reads what a pilot
// says, and takes gate A6 for runway 6. A stand can be called just that as well.
// Ground says whether another crossing follows only on the way to a runway, and
// where it does not say, the stand is meant.
func runwayTaxiedTo(surface contract.Surface, lent Crossing) (pavement, bool) {
	destination := strings.TrimSpace(lent.Destination)
	if destination == "" || lent.AnotherCrossing == nil && hasStand(surface, destination) {
		return pavement{}, false
	}
	for _, runway := range surface.Runways {
		for _, end := range runway.Ends {
			if strings.EqualFold(end.Ident, destination) {
				return pavement{runway: runway, name: contract.PavementName(runway.Name()), spoken: end.Ident}, true
			}
		}
	}
	return pavement{}, false
}

// hasStand reports a stand the field publishes under this name.
func hasStand(surface contract.Surface, name string) bool {
	return slices.ContainsFunc(surface.Nodes, func(node contract.SurfaceNode) bool {
		return node.Kind == contract.SurfaceParking && strings.EqualFold(strings.TrimSpace(node.Name), name)
	})
}

// anotherFollows reports a third runway still to cross on the way to the next one.
// Ground knows the route and says so. Where it did not, the diagram is judged.
func anotherFollows(surface contract.Surface, crossing, next pavement, lent Crossing, ownship contract.AircraftState) bool {
	if lent.AnotherCrossing != nil {
		return *lent.AnotherCrossing
	}
	return anotherToCross(surface, crossing, next, ownship)
}

// anotherToCross reports a third runway on the way to where the next one is departed
// from full length: its hold lines nearest the threshold, or the threshold itself
// where the field draws none. The taxi there is Ground's, and so is the next crossing.
// A line farther down the runway can be this side of it, and is not where the aircraft
// is going.
func anotherToCross(surface contract.Surface, crossing, next pavement, ownship contract.AircraftState) bool {
	threshold, _, found := ends(next)
	if !found {
		return false
	}
	start, here := threshold.Position(), ownship.Position()
	nearest := math.Inf(1)
	for _, node := range surface.Nodes {
		if holdsFor(node, next.runway) {
			nearest = math.Min(nearest, start.SurfaceMeters(node.Position()))
		}
	}
	if math.IsInf(nearest, 1) {
		return runwayBetween(surface, crossing, next, here, start)
	}
	for _, node := range surface.Nodes {
		at := node.Position()
		if holdsFor(node, next.runway) && start.SurfaceMeters(at) <= nearest+fullLengthMeters &&
			runwayBetween(surface, crossing, next, here, at) {
			return true
		}
	}
	return false
}

// parallel reports two runways laid the same way, in either direction.
func parallel(a, b pavement) bool {
	if len(a.runway.Ends) != 2 || len(b.runway.Ends) != 2 {
		return false
	}
	first, okA := runwayHeading(a.runway.Ends[0], a.runway.Ends[1])
	second, okB := runwayHeading(b.runway.Ends[0], b.runway.Ends[1])
	if !okA || !okB {
		return false
	}
	off := angleBetween(first, second)
	return off <= parallelDeg || off >= 180-parallelDeg
}
