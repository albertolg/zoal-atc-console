package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// wantsToCross reports that an aircraft lent here for a crossing has said
// something that means "I am ready".
//
// Deliberately broad, and safe because it is only ever asked of an aeroplane
// Ground already handed over for exactly this: a pilot at a hold line who
// checks in, reports holding short, or asks outright is telling this position
// the same thing. What it must not include is an act that means something else
// entirely — a go-around, a readback of a clearance already given.
func wantsToCross(said intent) bool {
	switch said {
	case intentContact, intentDepartureRequest, intentCrossingRequest, intentInboundReport,
		intentOffProcedure, intentUnknown:
		return true
	default:
		return false
	}
}

// cross is this position putting an aircraft over its own pavement.
//
// It is the whole of what the handoff was for, and it is one controller's
// decision end to end: Tower asks the authority whether the runway is free,
// takes it, and says the words itself. Nothing is coordinated and nobody
// speaks on anybody else's behalf, which is the difference between this and
// what it replaces.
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

	if refusal, refused := m.crossingRefusal(ctx, rec, input, surface, on); refused {
		rec.Add(eventCrossingHeld, crossingHeld{Runway: on.spoken, Reason: refusal.reason})
		return rec.speak(input, contract.CategoryInstruction, crossingUnavailableWords(callsign, on.spoken, refusal.words))
	}
	return m.issueCrossing(rec, input, surface, on, crossing, said)
}

// refusal is why a runway cannot be crossed now, and how that is said.
type refusal struct {
	reason string
	words  contract.Words
}

// crossingRefusal asks the two questions a crossing needs answered and takes
// the runway if both say yes. Surveillance says what is on the pavement; the
// authority says whether it has already been given away. A runway can be
// visibly clear and belong to an aircraft cleared onto it seconds ago
// (7110.65 3-9-6, 3-10-3). A third comes before either is taken: whether there
// is room on the other side (T62).
func (m *Module) crossingRefusal(ctx context.Context, rec *recorder, input contract.Input, surface contract.Surface, on pavement) (refusal, bool) {
	if track, busy := m.occupant(ctx, on.runway, input); busy {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "occupied", HeldBy: track.Callsign,
		})
		return refusal{reason: "occupied", words: reasonTrafficOnRunway}, true
	}
	if arriving, meters, inbound := onFinal(on.runway, input); inbound {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "traffic_on_final", HeldBy: arriving.Callsign,
		})
		return refusal{reason: "traffic_on_final", words: finalWords(meters)}, true
	}
	if track, standing := noRoomBeyond(surface, on, input); standing {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "no_room_beyond", HeldBy: track.Callsign,
		})
		return refusal{reason: "no_room_beyond", words: reasonTrafficBeyond}, true
	}
	standing, taken, reason := m.take(ctx, input, on, purposeCrossing, crossingHold)
	if !taken {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reason, HeldBy: standing.FlightID,
		})
		return refusal{reason: reason, words: spokenReason(standing.Purpose)}, true
	}
	return refusal{}, false
}

// issueCrossing says the crossing, the runway already taken for it.
func (m *Module) issueCrossing(rec *recorder, input contract.Input, surface contract.Surface, on pavement, crossing Crossing, said string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	words := crossWords(callsign, on.spoken)
	next := departingBeyond(surface, on, crossing, input.World.Ownship)
	if next != "" {
		words = crossHoldShortWords(callsign, on.spoken, next)
	}
	if actual, wrong := misplaced(surface, input.World.Ownship, said); wrong &&
		strings.EqualFold(actual.runway.Name(), on.runway.Name()) {
		// Reported at another runway: the correction goes in front (T33).
		words = correctedWords(callsign, on.spoken, words)
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeCrossing})
	meters, _ := metersFromRunway(on.runway, input.World.Ownship)
	rec.Add(eventCrossingIssued, crossingIssued{
		Runway: on.spoken, ID: input.TransmissionID(), Phrase: contract.PhraseOf(words), HoldShort: next, Meters: meters,
		Side: sideOf(on.runway, input.World.Ownship.Position()),
	})
	return rec.instruct(input, contract.CategoryClearance, words, (&Crossing{Runway: on.spoken, HoldShort: next}).elements(),
		readbacks.Arm(input.TransmissionID(), input.Since()))
}

// Crossing to depart from the next runway.
//
// Out of Incheon AC21 was taxied to 33R, which meant crossing 33L. Tower
// cleared "cross runway three three left", and once the aircraft was across
// sent it back to Ground — at the 33R hold line, four hundred metres on —
// and Ground sent it straight back to Tower: two frequency changes and a
// confused Ground for an aircraft that was already at its departure runway
// (T32). Where the runway a crossing aircraft is taxiing to is the next one
// along, the crossing clearance stops it there, and Tower keeps it to depart.

// adjacentRunwayMeters is how close the departure runway's threshold — where
// its takeoff roll starts — must be to an aircraft at the crossing for the
// crossing to end at its hold line. Measured to the threshold and not to the
// runway: crossing 33L at midfield puts 33R's pavement four hundred metres
// away and its departure end two kilometres down a taxiway, and that taxi is
// Ground's. At Incheon the crossing was 540 metres from 33R's threshold. Only
// parallels, within parallelDeg: a runway that intersects the one crossed is
// near the crossing wherever it is departed from, and is measured to its hold
// line instead (holdLineBeyond).
const (
	adjacentRunwayMeters = 800.0
	parallelDeg          = 30.0
)

// departingBeyond is the runway the crossing aircraft is taxiing to, said as
// it is said, where that is a different runway close enough beyond this one
// that the crossing ends at its hold line. Nothing otherwise.
func departingBeyond(surface contract.Surface, crossing pavement, lent Crossing, ownship contract.AircraftState) string {
	if strings.TrimSpace(lent.Destination) == "" {
		return ""
	}
	next, resolved := runwayFor(surface, State{}, lent.Destination, "")
	if !resolved || next.name == crossing.name {
		return ""
	}
	if !parallel(crossing, next) {
		// A runway that intersects the one crossed is near it everywhere, so
		// what counts is its hold line, just the other side (T61). One asked
		// for from an intersection is held at a line this cannot tell from the
		// others.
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
