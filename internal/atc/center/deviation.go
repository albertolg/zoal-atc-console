package center

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Deviations around weather.
//
// Into Miami the pilot asked for "radar vectors for arrival to avoid weather in
// front", with a line of cells across the CSTAL three, and Center had no act
// for it: stood by, reasoned, and answered "unable, Center has no information
// on that" (C41). Weather is the commonest reason a pilot asks an enroute
// controller to leave their route, and FAA JO 7110.65 2-6-4 is the answer:
// approve the deviation, with whatever restriction traffic needs, and say where
// the aircraft is to rejoin — "deviation left of course approved, when able
// proceed direct RECEK".
//
// A deviation and not a vector, because the pilot is the one with the weather
// on a screen. This console receives the simulator's weather file and the
// conditions at the aircraft, not a radar picture of the cells, so a heading it
// chose around them would be a guess dressed as an instruction. What it does
// hold is the traffic, and that is the controller's part of 2-6-4: a side with
// an aircraft on it inside the vertical minimum is not approved, and where both
// sides have one the deviation is refused with the reason (2-6-4 c). The ground
// is the other: a side with high ground the aircraft cannot be kept over is
// refused the same way (terrain.go).

const (
	// rejoinBeyondNM is how far ahead the fix the aircraft rejoins at has to
	// be: past the weather it is deviating around, not the next point a few
	// miles on.
	rejoinBeyondNM = 25.0
)

// deviation answers a pilot asking to deviate around weather.
func (m *Module) deviation(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.IdentifiedBy != input.Station.ID {
		return m.identify(ctx, rec, state, input, judged)
	}
	if state.handedOnBy(input.Station.ID) && state.Handoff != "" {
		return m.sayHandoffAgain(ctx, rec, state, input, false)
	}
	asked := strings.ToLower(judged.Slot("direction"))
	left, right := asked != "right", asked != "left"
	blockedLeft, blockedRight := m.deviationTraffic(ctx, state, input)
	if left && blockedLeft != nil {
		left = false
	}
	if right && blockedRight != nil {
		right = false
	}
	left = left && m.deviationClear(ctx, state, input, -deviationDeg)
	right = right && m.deviationClear(ctx, state, input, deviationDeg)
	if !left && !right {
		refused := blockedLeft
		if refused == nil {
			refused = blockedRight
		}
		// Traffic on the other side is not why the side asked for is refused:
		// the ground is.
		if (asked == "left" && blockedLeft == nil) || (asked == "right" && blockedRight == nil) {
			refused = nil
		}
		// The side not asked for, where it is clear, is offered rather than
		// approved: the pilot knows where the weather is and this position
		// does not (2-6-4 c, "issue alternatives").
		alternative := ""
		switch {
		case asked == "left" && blockedRight == nil && m.deviationClear(ctx, state, input, deviationDeg):
			alternative = "right"
		case asked == "right" && blockedLeft == nil && m.deviationClear(ctx, state, input, -deviationDeg):
			alternative = "left"
		}
		if refused == nil {
			rec.Add(eventDeviationRefused, deviationRefused{Direction: asked, Reason: string(heldByTerrain)})
			return rec.speak(input, contract.CategoryAdvisory,
				unableDeviationWords(callsign, asked, heldByTerrain, nil, alternative))
		}
		rec.Add(eventDeviationRefused, deviationRefused{Direction: asked, TrackID: refused.ID})
		where := see(input.World.Ownship, refused.LatitudeDeg, refused.LongitudeDeg)
		return rec.speak(input, contract.CategoryAdvisory,
			unableDeviationWords(callsign, asked, heldByTraffic, trafficWords("", where, *refused), alternative))
	}
	direction := "left and right"
	switch {
	case left && !right:
		direction = "left"
	case right && !left:
		direction = "right"
	}
	var sides []float64
	if left {
		sides = append(sides, -deviationDeg)
	}
	if right {
		sides = append(sides, deviationDeg)
	}
	if state.DescendVia || state.ViaSuspended {
		return m.deviateOffArrival(ctx, rec, state, input, direction, sides)
	}
	fix, level := m.deviationOver(ctx, state, input, m.rejoinFix(ctx, input), sides)
	rec.Add(eventDeviationApproved, deviationApproved{Direction: direction, Fix: fix, AltitudeFt: level})
	words, elements, timers := m.withLevel(rec, state, input, level, deviationWords(callsign, direction, fix), nil)
	if fix == "" && level == 0 {
		return rec.speak(input, contract.CategoryAdvisory, words)
	}
	timers = append(timers, readbacks.Arm(input.TransmissionID(), input.Since()))
	if fix == "" {
		return rec.instruct(input, contract.CategoryInstruction, words, elements, timers...)
	}
	// "When able proceed direct" is a direct clearance, read back and checked
	// like the one a pilot asks for.
	rec.Add(eventDirectCleared, directCleared{Fix: fix, ID: input.TransmissionID(), Phrase: contract.PhraseOf(words)})
	return rec.instruct(input, contract.CategoryClearance, words, elements, timers...)
}

// deviationClear reports a side of its track an aircraft can be kept clear of
// the ground on, at the level it is going to or at another this position can
// give. Off an arrival the deviation comes with a level of its own, so there it
// is asked about from where the aircraft is.
func (m *Module) deviationClear(ctx context.Context, state State, input contract.Input, offDeg float64) bool {
	ownship := input.World.Ownship
	going := goingTo(state, ownship)
	if state.DescendVia || state.ViaSuspended {
		going = ownship.AltitudeFtMSL
	}
	if m.terrain == nil || ownship.GroundspeedKts <= 0 || min(going, ownship.AltitudeFtMSL) >= highestMinimumFt {
		return true
	}
	off := deviationWay(ownship, offDeg, int(going))
	_, clears := m.overGround(ctx, input, going, m.minimumAlong(ctx, input, off), off)
	return clears
}

// deviationOver is the level the ground asks for with a deviation to these
// sides and the direct that ends it, and the fix of that direct. Where it is
// only the direct that cannot be kept clear, the deviation is approved without
// one, and the pilot says when they are able to come back.
func (m *Module) deviationOver(ctx context.Context, state State, input contract.Input, fix string, sides []float64) (string, int) {
	ownship := input.World.Ownship
	going := goingTo(state, ownship)
	if m.terrain == nil || ownship.GroundspeedKts <= 0 || min(going, ownship.AltitudeFtMSL) >= highestMinimumFt {
		return fix, 0
	}
	var ways []way
	for _, offDeg := range sides {
		ways = append(ways, deviationWay(ownship, offDeg, int(going)))
	}
	if direct, ahead := m.wayDirect(ctx, input, fix); ahead {
		back := append(slices.Clone(ways), direct)
		if level, clears := m.overGround(ctx, input, going, m.minimumAlong(ctx, input, back...), back...); clears {
			return fix, level
		}
		fix = ""
	}
	level, _ := m.overGround(ctx, input, going, m.minimumAlong(ctx, input, ways...), ways...)
	return fix, level
}

// deviationTraffic is the nearest aircraft on each side of this one's track
// that a deviation that way would turn it toward: within deviationTrafficNM and
// inside the vertical minimum of where the aircraft is now. Where it is going
// is not the question — a deviation is minutes, not the descent — and asking
// it refused a replayed Miami arrival a deviation over a B738 twenty-four miles
// away and eight thousand feet below.
func (m *Module) deviationTraffic(ctx context.Context, _ State, input contract.Input) (left, right *contract.Track) {
	ownship := input.World.Ownship
	radians := ownship.HeadingDeg * math.Pi / 180
	leftNM, rightNM := math.Inf(1), math.Inf(1)
	for _, other := range m.others(ctx, input) {
		feet := other.Track.AltitudeFtMSL
		if math.Abs(feet-ownship.AltitudeFtMSL) >= contract.VerticalMinimumFt(ownship.AltitudeFtMSL, feet) {
			continue
		}
		ownshipPosition := ownship.Position()
		east, north := ownshipPosition.OffsetMeters(other.Track.Position())
		along := (east*math.Sin(radians) + north*math.Cos(radians)) / metersPerNauticalMile
		across := (east*math.Cos(radians) - north*math.Sin(radians)) / metersPerNauticalMile
		distance := math.Hypot(along, across)
		if along < -terminalBehindNM || distance > deviationTrafficNM {
			continue
		}
		track := other.Track
		if across < 0 && distance < leftNM {
			left, leftNM = &track, distance
		}
		if across >= 0 && distance < rightNM {
			right, rightNM = &track, distance
		}
	}
	return left, right
}

// deviationTrafficNM is how near another aircraft has to be for a deviation
// toward it to matter: two radar minima, and what twenty degrees off course
// covers in a few minutes.
const deviationTrafficNM = 10.0

// terminalBehindNM is how far behind the aircraft traffic still counts: a
// deviation does not turn it around.
const terminalBehindNM = 5.0

// rejoinFix is the first point on the route ahead that is far enough on to be
// past the weather, or nothing where the route cannot be placed.
func (m *Module) rejoinFix(ctx context.Context, input contract.Input) string {
	points, next, found := m.routeAhead(ctx, input)
	if !found {
		return ""
	}
	ownship := input.World.Ownship
	for i := next; i < len(points); i++ {
		ownshipPosition := ownship.Position()
		if ownshipPosition.DistanceNM(geo.At(points[i].latitude, points[i].longitude)) >= rejoinBeyondNM {
			return points[i].ident
		}
	}
	return ""
}

// deviationWords approves a deviation, with where to rejoin (FAA JO 7110.65
// 2-6-4). The rejoin is "when able proceed direct" in both countries' usage.
func deviationWords(callsign, direction, fix string) contract.Words {
	words := approvedWords(direction)
	if fix != "" {
		return address(callsign, then(joined(", ", words, line("when_able_direct", "fix", spokenFix(fix))), "."))
	}
	return address(callsign, then(joined(", ", words, line("advise_when_on_course")), "."))
}

// approvedWords is "deviation left of course approved", or both ways.
func approvedWords(direction string) contract.Words {
	if direction == "left and right" {
		return line("deviations_approved")
	}
	return line("deviation_approved", "direction", sideWords(direction))
}

// sideWords is "left" or "right" as it is said.
func sideWords(direction string) contract.Words {
	switch direction {
	case "left", "right":
		return line("side_" + direction)
	}
	return literal(direction)
}

// unableDeviationWords refuses a deviation, says why, and offers the other side
// where it is clear or asks the pilot what they will do where it is not.
func unableDeviationWords(callsign, direction string, held heldBy, traffic contract.Words, alternative string) contract.Words {
	words := line("unable_deviation")
	if direction == "left" || direction == "right" {
		words = line("unable_deviation_side", "direction", sideWords(direction))
	}
	parts := []contract.Words{line("due_"+string(held), "words", words)}
	if traffic != nil {
		// "Due traffic, two o'clock, niner miles", not "due traffic, traffic".
		parts = append(parts, func(language contract.Language) string {
			said := strings.TrimSuffix(strings.TrimSpace(traffic.In(language)), ".")
			said = contract.Uncapitalised(said)
			return strings.TrimPrefix(said, contract.Uncapitalised(line("traffic_word").In(language))+", ")
		})
	}
	if alternative != "" {
		parts = append(parts, line("advise_if_able_deviation", "direction", sideWords(alternative)))
	} else {
		parts = append(parts, line("advise_intentions"))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// Off the arrival.
//
// A descend-via clearance is a lateral path and a vertical one together, and
// an aircraft deviating around weather has left the path the altitudes are
// published along: it can no longer meet them, and the separation the
// procedure was providing is now the controller's to provide by hand. So the
// deviation cancels the descend-via and comes with an altitude to maintain
// (FAA JO 7110.65 2-6-4, 4-5-7; AIM 5-4-1) — "deviations left and right of
// course approved, maintain flight level two four zero". The arrival is not
// given back on its own: the pilot is the one who knows when the weather is
// behind them, and says so with a request to go direct to a fix on it, which
// is answered "proceed direct RECEK, descend via the CSTAL three arrival".

// deviateOffArrival approves a deviation for an aircraft descending via its
// arrival, with the altitude it now maintains.
func (m *Module) deviateOffArrival(ctx context.Context, rec *recorder, state State, input contract.Input, direction string, sides []float64) (contract.Outcome, error) {
	level, verb, owedFt := m.deviationLevel(ctx, input, sides)
	id := input.TransmissionID()
	words := deviationAltitudeWords(input.Flight.Callsign, direction, level, verb, input.Station.Standard())
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: Assignment{ID: id, AltitudeFt: level, Phrase: contract.PhraseOf(words)}})
	rec.Add(eventDeviationApproved, deviationApproved{Direction: direction, AltitudeFt: level, CancelsVia: true})
	if owedFt > 0 {
		rec.Add(eventLevelOwed, levelOwed{AltitudeFt: owedFt, OverGround: true})
	}
	timers := []contract.TimerChange{readbacks.Arm(id, input.Since())}
	if state.Assigned != nil && !state.Assigned.ReadBack {
		timers = append(timers, readbacks.Cancel(state.Assigned.ID))
	}
	return rec.speak(input, contract.CategoryInstruction, words, timers...)
}

// deviationLevel is the altitude an aircraft leaving its arrival is given.
//
// It was descending via the arrival, and it keeps coming down: the level is
// the descent this position plans for an arrival anyway (descentTarget), or
// the nearest above it that is separated from everybody. Out of Miami into
// Punta Cana, ACA252 was descending via the POKE2B at 2,400 feet a minute
// through flight level three seven two and asked to deviate left; it was told
// "descend to flight level three seven zero" — the thousand beneath it, which
// it had passed before the words were spoken — and then "verify assigned
// altitude" for continuing the descent it had been cleared for (C89).
//
// An aircraft no level beneath it can be given to is stopped where it is,
// which is the thousand at or below its readout, or the one above where the
// ground needs it. owedFt is the rest of the descent where high ground stopped
// it.
func (m *Module) deviationLevel(ctx context.Context, input contract.Input, sides []float64) (levelFt int, verb levelVerb, owedFt int) {
	ownship := input.World.Ownship
	here := readout(ownship, int(ownship.AltitudeFtMSL))
	if target, found := m.descentTarget(ctx, input, descentFloorFt); found {
		floor := m.deviationFloor(ctx, input, sides, target)
		if floor > target {
			owedFt = target
		}
		for level := max(target, floor); float64(level) < here-levelledFt; level += 1000 {
			if _, lost := m.conflict(ctx, input, level); !lost {
				return level, verbDescend, owedFt
			}
		}
	}
	descending := func(level int) levelVerb {
		if here-float64(level) > levelledFt {
			return verbDescend
		}
		return verbMaintain
	}
	base := int(here/1000) * 1000
	floor := m.deviationFloor(ctx, input, sides, base)
	if floor > base {
		return floor, verbTo(floor, here), owedFt
	}
	for level := base; level > 0 && level >= max(base-2000, floor); level -= 1000 {
		if _, lost := m.conflict(ctx, input, level); !lost {
			return level, descending(level), owedFt
		}
	}
	return base, descending(base), owedFt
}

// deviationFloor is the lowest level to these sides of the track on the way to
// levelFt, or zero where the ground is under it.
func (m *Module) deviationFloor(ctx context.Context, input contract.Input, sides []float64, levelFt int) int {
	ownship := input.World.Ownship
	reached := aboveSea(ownship, levelFt)
	if m.terrain == nil || ownship.GroundspeedKts <= 0 || reached >= highestMinimumFt {
		return 0
	}
	var ways []way
	for _, offDeg := range sides {
		ways = append(ways, deviationWay(ownship, offDeg, levelFt))
	}
	if minimum := m.minimumAlong(ctx, input, ways...); minimum.Known() && float64(minimum.AltitudeFt) > reached {
		return levelOver(ownship, minimum.AltitudeFt)
	}
	return 0
}

// levelledFt is how far from an altitude an aircraft is still at it.
const levelledFt = 300

func deviationAltitudeWords(callsign, direction string, level int, verb levelVerb, standard contract.Standard) contract.Words {
	return address(callsign, then(joined(", ", approvedWords(direction), assignWords(verb, level, standard)), "."))
}

// rejoinArrivalWords puts an aircraft that deviated back onto its arrival at a
// fix on it, and gives it the arrival's altitudes back (FAA JO 7110.65 4-5-7:
// "proceed direct LEMON, descend via the MUDDE THREE arrival"; NAV CANADA's
// RNAV phraseology rejoins with "rejoin STAR").
func rejoinArrivalWords(callsign, fix, procedure, landing string, canadian bool) contract.Words {
	direct := line("proceed_direct", "fix", spokenFix(fix))
	if canadian {
		direct = line("proceed_direct_rejoin", "fix", spokenFix(fix))
	}
	parts := []contract.Words{direct, line("descend_via_arrival", "procedure", spokenProcedure(procedure))}
	if landing != "" {
		parts = append(parts, landingSaid(landing))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}
