package center

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handlePilot is what Center does when somebody talks to it.
func (m *Module) handlePilot(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	// The readback of a frequency change is not a call. This position has sent
	// the aircraft on, and a transmission naming another channel is the pilot
	// saying the new one back. Answering it would hold them on a frequency they
	// were told to leave.
	if (state.HandedTo != "") && input.Transcript != nil &&
		contract.NamesAnotherFrequency(input.Transcript.Text, input.Station.FrequencyHz) {
		return contract.Outcome{NoActionReason: "center_handoff_read_back"}, nil
	}
	if !input.OnFrequency() {
		return contract.Outcome{NoActionReason: "aircraft_not_on_center_frequency"}, nil
	}
	// A question asked by button names its fact, so it is answered now,
	// before anything is judged and whatever else this position is waiting
	// for: a readback still owed is still owed afterwards.
	if said, asked := m.pressedQuestion(ctx, state, input); asked {
		return (&recorder{}).speak(input, contract.CategoryAdvisory, said)
	}
	return m.called(ctx, state, stateVersion, input)
}

// called is what Center does with a call it has to understand: read, put on
// record, and answered by what it was.
func (m *Module) called(ctx context.Context, state State, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	heard, judgeErr := m.hear(ctx, rec, state, stateVersion, input)
	if judgeErr != nil {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	judged := heard.primary()
	interpreted := judged.Intent
	callsign := input.Flight.Callsign
	if _, owed := owedReadback(state); owed && interpreted == intentReadback && input.Transcript.Selection != nil &&
		state.handedOnBy(input.Station.ID) && state.IdentifiedBy == input.Station.ID {
		// Told something about traffic after the frequency, and saying it
		// back. Ignored, it stays owed, and the pilot says it again instead of
		// leaving.
		return m.readback(ctx, rec, state, stateVersion, input)
	}
	if state.Emergency == nil && state.handedOnBy(input.Station.ID) && (heard.Doubted || interpreted == intentReadback ||
		interpreted == intentOffProcedure || interpreted == intentUnknown) {
		// Handed on, and what came back is a sign-off: the new frequency said
		// back in a form the matcher above could not read, or nothing this
		// position can place. Answering it would keep the pilot here and occupy
		// the model for no reason.
		return rec.Silent("center_handed_on")
	}
	if stillHere(state, input) && (m.backInOwnSky(ctx, state, input) || m.handoffOverHere(ctx, state, input)) {
		// The handoff does not stand, and this position works the call: the
		// aircraft was handed to another centre and is in this one's own sky
		// with no boundary ahead, or was handed to a terminal whose sky is no
		// longer near it.
		rec.Add(eventHandoffWithdrawn, handoffWithdrawn{At: input.Since()})
		state.withdrawHandoff()
	}
	if stillHere(state, input) && interpreted != intentDistress && interpreted != intentUrgency {
		// Handed on and calling here anyway: whatever they asked, the answer is
		// the frequency they were given, because a controller who has handed an
		// aircraft on no longer works it.
		return m.sayHandoffAgain(ctx, rec, state, input, false)
	}
	if state.Emergency != nil {
		// An aircraft in an emergency naming a field, whatever else the call
		// was read as. An identifier spelled out in answer to "say airport" can
		// be read as nothing procedural.
		switch interpreted {
		case intentDirectRequest, intentOffProcedure, intentUnknown:
			if m.saidAirport(ctx, state, input, judged) != "" {
				return m.landing(ctx, rec, state, input, judged)
			}
		}
	}
	if heard.Doubted {
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt, not one this position has no act
		// for, so nothing is reasoned from it.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	if interpreted != intentDistress && interpreted != intentUrgency {
		if outcome, taken, err := m.terrainAnswered(ctx, rec, state, stateVersion, input, interpreted); taken || err != nil {
			return outcome, err
		}
	}

	if interpreted != intentDistress && interpreted != intentUrgency && state.Emergency == nil {
		// Never in an emergency: a mayday that mentions its altitude is
		// answered as the mayday, not given a level.
		if outcome, answered, err := m.reconcileAltitude(ctx, rec, state, input, judged); answered || err != nil {
			return outcome, err
		}
	}

	switch interpreted {
	case intentDistress, intentUrgency:
		return m.emergency(ctx, rec, state, input, judged)

	case intentLandingRequest:
		if state.Emergency != nil {
			return m.landing(ctx, rec, state, input, judged)
		}
		return m.unplaced(ctx, rec, state, input)

	case intentRadioCheck:
		return rec.speak(input, contract.CategoryAdvisory, radioCheckWords(callsign))

	case intentCheckIn:
		return m.identify(ctx, rec, state, input, judged)

	case intentAltitudeRequest:
		if state.IdentifiedBy != input.Station.ID && judged.Slot("altitude_ft") == "" &&
			judged.Slot("direction") == "" {
			// A first call naming no level is no request for one. It is the
			// check-in, reporting what the aircraft is doing ("descend via
			// WYNDE three").
			return m.identify(ctx, rec, state, input, judged)
		}
		if m.firstCallAsking(ctx, state, input, judged) {
			// The check-in and the request in one call are answered in one
			// transmission: "radar contact, climb and maintain flight level
			// three five zero". Answered as the request alone, the pilot was
			// never told they were identified.
			rec.Add(eventRadarContact, radarContact{Station: input.Station.ID, ID: input.TransmissionID()})
			rec.identifying = true
		}
		return m.assign(ctx, rec, state, input, judged)

	case intentDirectRequest:
		return m.answerRoute(ctx, rec, state, input, judged)

	case intentTrafficInSight:
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))

	case intentReadback:
		if state.IdentifiedBy != input.Station.ID {
			// Nothing this position said can be read back to it yet. A first
			// call reporting a climb can read like a readback; it is the
			// check-in.
			return m.identify(ctx, rec, state, input, judged)
		}
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentFrequencyChange:
		return m.frequencyChange(ctx, rec, state, input)

	case intentSayAgain:
		return m.sayItAgain(rec, state, input)

	case intentWeatherDeviation:
		return m.answerRoute(ctx, rec, state, input, judged)

	case intentOnCourse:
		return m.onCourse(ctx, rec, state, input, judged)

	case intentStandingBy:
		// "Stand by" asks the frequency to wait, and the answer is silence. An
		// instruction still waiting for its readback has its clock started
		// again, so the pilot is not reminded while they are busy.
		if state.Assigned != nil && !state.Assigned.ReadBack {
			return rec.Silent("center_pilot_standing_by",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		return rec.Silent("center_pilot_standing_by")

	case intentOffProcedure, intentUnknown:
		// Understood, and on no procedural list. "Say again" would tell the
		// pilot the words did not arrive, so they are told to stand by and
		// answered from what this position holds.
		return m.unplaced(ctx, rec, state, input)

	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
}

// hear reads a transmission and puts on record what was made of it, a judgement
// that failed included.
func (m *Module) hear(ctx context.Context, rec *recorder, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	heard, judgeErr := m.judge(ctx, state, stateVersion, input)
	// A newer transmission that has reached this position is the thing to
	// answer now, and the older question is retired.
	questions.Overtaken(&rec.Recorder, state.Asking, input)
	rec.Add(eventPilotTurnObserved, heard.Observed(intentUnknown, judgeErr))
	return heard, judgeErr
}

// identify is the check-in.
//
// An enroute controller's claim on an aircraft is its airspace. An aircraft
// inside the boundary this position works is identified here, and one that is
// not is sent to whoever owns the sky it is in.
func (m *Module) identify(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if input.World.Ownship.OnGround {
		// An aircraft on the ground is not identified: no radar sees it on the
		// ramp, and "radar contact" would tell the pilot this controller has
		// them. The call is acknowledged and nothing is taken on; a clearance
		// at a field with no tower is Delivery's, on this channel.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	contact := radarContact{}
	if altitude, ok := requestedAltitude(judged.Slot("altitude_ft")); ok {
		contact.AltitudeFt = altitude
	}

	if owner := m.someoneElses(ctx, state, input); owner.ID != "" {
		words := contactWords(callsign, spokenPosition(m.calledAs(ctx, owner)), owner.FrequencyHz, input.Station.Standard())
		// A radar position is asked first, and the pilot told to stand by
		// meanwhile. One that refuses would have sent them straight back here.
		// Refused, the aircraft is this position's, and the check-in goes on
		// below.
		outcome, handled, proceed, err := m.offerFirst(ctx, rec, state, input, owner, words, true)
		if handled || err != nil {
			return outcome, err
		}
		if proceed {
			return m.handOver(ctx, rec, state, input, owner, contract.PhraseOf(words))
		}
	}

	// Identified here already, and calling again. "Radar contact" is said once;
	// after that the pilot hears what is still owed to them, or a roger.
	if state.IdentifiedBy != "" && state.IdentifiedBy == input.Station.ID {
		// A level named by an aircraft this position already has, and not the
		// level it is at, is treated as a request: a transcriber can lose the
		// "request". Answering "roger" would sound like the level was granted.
		// It goes through every rule a request does.
		if contact.AltitudeFt > 0 &&
			math.Abs(float64(contact.AltitudeFt)-input.World.Ownship.AltitudeFtMSL) >= reportedLevelToleranceFt {
			return m.assign(ctx, rec, state, input, judged)
		}
		cruise, wanted, expect, owed := m.climbing(ctx, state, input)
		if wanted > 0 {
			rec.Add(eventAltitudeRefused, altitudeRefused{AltitudeFt: wanted, Reason: "traffic", Owed: true})
		}
		if owed {
			assignment := owedAssignment(input, cruise, wanted, expect)
			rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
			return rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input),
				readbacks.Arm(assignment.ID, input.Since()))
		}
		if wanted > 0 {
			return rec.speak(input, contract.CategoryAdvisory,
				unableTrafficWords(callsign, wanted, 0, true, input.Station.Standard()))
		}
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}

	contact.FromFt = int(readout(input.World.Ownship, contact.AltitudeFt))
	if whereItIs(contact.FromFt, contact.AltitudeFt) && reported(state, input.World.Ownship) > 0 {
		// Where the aircraft is, on its way to the level Departure said.
		contact.AltitudeFt = 0
	}
	contact.Station, contact.ID = input.Station.ID, input.TransmissionID()
	rec.Add(eventRadarContact, contact)
	if heading, reported := reportedHeading(judged.Slot("heading")); reported && state.OnVector == nil {
		// A vector somebody else gave, which is this position's to end now.
		rec.Add(eventVectorTaken, OnVector{HeadingDeg: heading, From: "pilot"})
	}
	if unconfirmed := state.Assigned; unconfirmed != nil && !unconfirmed.ReadBack && unconfirmed.Text != "" {
		// An instruction the last position gave and never heard back. The
		// check-in may report something else, so the position now working the
		// aircraft says what stands.
		return rec.instruct(input, contract.CategoryInstruction,
			together(callsign, radarContactWords(callsign, input.Station.Standard()), unconfirmed.Words()),
			contract.Identified(unconfirmed.elements(input)...),
			readbacks.Arm(unconfirmed.ID, input.Since()))
	}

	// Radar contact, and the rest of the climb in the same transmission where
	// the strip says one is owed (climb.go).
	identified := radarContactWords(callsign, input.Station.Standard())
	cruise, wanted, expect, owed := m.climbing(ctx, state, input)
	if wanted > 0 {
		// The filed level is taken by traffic. It is still owed, and given when
		// the traffic is clear.
		rec.Add(eventAltitudeRefused, altitudeRefused{AltitudeFt: wanted, Reason: "traffic", Owed: true})
	}
	if !owed {
		if wanted > 0 {
			// Owed a level, and traffic holds every one between here and it.
			// The pilot is told so, as a request for the level would have been
			// answered.
			return rec.instruct(input, contract.CategoryAdvisory,
				together(callsign, identified, unableTrafficWords(callsign, wanted, 0, true, input.Station.Standard())),
				contract.Identified())
		}
		return rec.instruct(input, contract.CategoryAdvisory, identified, contract.Identified())
	}
	// The assignment is the level alone. With the identification kept in front
	// of it, every later repeat of the level would say "radar contact" again.
	assignment := owedAssignment(input, cruise, wanted, expect)
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	// An instruction rather than an advisory, because the level has to be read
	// back.
	return rec.instruct(input, contract.CategoryInstruction, together(callsign, identified, assignment.Words()), contract.Identified(assignment.elements(input)...),
		readbacks.Arm(assignment.ID, input.Since()))
}

// someoneElses is the position an aircraft calling here is sent to, where the
// sky it is in is not this position's; empty where it is identified here.
func (m *Module) someoneElses(ctx context.Context, state State, input contract.Input) contract.StationView {
	owner, known := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	if !known || mine(owner, input) || handedUpToHere(state, owner) || m.climbingOut(ctx, input, owner) ||
		m.handedHereEarly(ctx, state, input, owner) || m.notThisArrivals(ctx, input, owner) {
		return contract.StationView{}
	}
	redirect := m.departingFrom(ctx, input, owner)
	if redirect.FrequencyHz == input.Station.FrequencyHz {
		// Its departure seat is this channel: this controller.
		return contract.StationView{}
	}
	return redirect
}

// firstCallAsking is a first call to this position that names the level it
// asks for, from an aircraft this position identifies: in the air, and in its
// own sky. One in somebody else's is answered as before.
func (m *Module) firstCallAsking(ctx context.Context, state State, input contract.Input, judged judgement) bool {
	if state.IdentifiedBy == input.Station.ID || input.World.Ownship.OnGround {
		return false
	}
	if _, named := requestedAltitude(judged.Slot("altitude_ft")); !named {
		return false
	}
	return m.someoneElses(ctx, state, input).ID == ""
}

// owedAssignment is the level climbing owes an aircraft, in the words that fit
// it: the level itself, the top of this position's sky, or part of the way to
// one that traffic holds.
func owedAssignment(input contract.Input, cruise, wanted int, expect string) Assignment {
	callsign, standard := input.Flight.Callsign, input.Station.Standard()
	climb := float64(cruise) > input.World.Ownship.AltitudeFtMSL
	words := altitudeWords(callsign, cruise, climb, standard)
	if expect != "" {
		// The top of this position's sky, and who gives the rest.
		words = nearestLevelWords(callsign, nil, cruise, true, expect, standard)
	}
	if wanted > 0 {
		words = partWayWords(callsign, cruise, climb, standard)
	}
	return Assignment{ID: input.TransmissionID(), AltitudeFt: cruise, Phrase: contract.PhraseOf(words)}
}

// assign is a pilot asking for a level.
//
// The published boundary says whether the level is this controller's to give,
// and FAA JO 7110.65 4-5-2 says whether it is right for the direction the
// aircraft is going.
func (m *Module) assign(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	requested, given := requestedAltitude(judged.Slot("altitude_ft"))
	if !given {
		if strings.EqualFold(strings.TrimSpace(judged.Slot("direction")), "lower") {
			if outcome, answered, err := m.lower(ctx, rec, state, input); answered || err != nil {
				return outcome, err
			}
		}
		return rec.speak(input, contract.CategoryAdvisory, sayAltitudeWords(callsign))
	}
	if standing := state.Assigned; standing != nil && standing.AltitudeFt == requested {
		return rec.instruct(input, contract.CategoryInstruction, standing.Words(), standing.elements(input),
			readbacks.Arm(standing.ID, input.Since()))
	}

	// What is given is the level requested where it can be, and otherwise the
	// one as near to it as this position can give, with what to expect (FAA JO
	// 7110.65 4-3-2e). It is refused outright only when there is nothing to
	// give.
	current := input.World.Ownship.AltitudeFtMSL
	climbing := float64(requested) > current
	level, expect := requested, ""
	var why contract.Words
	course := m.courseOfFlight(ctx, input)
	if wrongDirection(requested, course) && !m.arrivingDescent(ctx, input, requested) {
		rec.Add(eventAltitudeRefused, altitudeRefused{
			AltitudeFt: requested, Reason: "wrong_direction_altitude",
		})
		right, found := rightDirection(requested, current, course)
		if !found {
			return rec.speak(input, contract.CategoryAdvisory,
				unableAltitudeWords(callsign, line("wrong_direction_altitude"), ""))
		}
		level, why = right, line("unable_level_wrong_direction", "level", spokenAltitude(requested))
	}
	if next, elsewhere := m.elsewhere(ctx, input, level); elsewhere {
		rec.Add(eventAltitudeRefused, altitudeRefused{
			AltitudeFt: level, Reason: "outside_this_airspace",
		})
		own, found := m.nearestOwnLevel(ctx, input, level, course)
		if !found {
			return rec.speak(input, contract.CategoryAdvisory,
				unableAltitudeWords(callsign, nil, next))
		}
		level, expect = own, next
	}

	// Separated from every other aircraft, or not given (FAA JO 7110.65 5-5-4,
	// 4-5-1). Nor is a descent off the published route into the ground
	// (terrain.go).
	if partial, held := m.clearLevel(ctx, state, input, level); held != heldByNothing {
		// Owed is this position's own level, never the one it has just said
		// is somebody else's or the wrong way.
		rec.Add(eventAltitudeRefused, altitudeRefused{AltitudeFt: level, Reason: string(held), Owed: true})
		text := unableForNowWords(held, callsign, level, partial, climbing, input.Station.Standard())
		if partial == 0 {
			return rec.speak(input, contract.CategoryAdvisory, text)
		}
		assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: partial, Phrase: contract.PhraseOf(text), Lowered: !climbing}
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
		return rec.instruct(input, contract.CategoryInstruction, text, assignment.elements(input),
			readbacks.Arm(assignment.ID, input.Since()))
	}

	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: level,
		Phrase:  contract.PhraseOf(nearestLevelWords(callsign, why, level, climbing, expect, input.Station.Standard())),
		Lowered: !climbing,
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	return rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input),
		readbacks.Arm(assignment.ID, input.Since()))
}

// rightDirection is the level for the direction of flight nearest a
// wrong-direction request, in the direction the pilot asked to go (FAA JO
// 7110.65 4-5-2).
//
// Up to FL410 the table alternates by a thousand feet, so the level either side
// of a wrong one is right. The one nearer the aircraft is preferred: asked for
// FL360 eastbound from FL300, FL350 is still a climb. Where that one is no
// change at all, as when asked for FL360 from FL350, it is the level beyond,
// FL370. A level the table does not cover, or no change from where the aircraft
// is, is not found.
func rightDirection(requestedFt int, currentFt float64, course flightCourse) (int, bool) {
	toward, beyond := requestedFt-1000, requestedFt+1000
	if float64(requestedFt) < currentFt {
		toward, beyond = requestedFt+1000, requestedFt-1000
	}
	for _, candidate := range []int{toward, beyond} {
		if candidate <= hemisphericFloorFt || candidate > hemisphericCeilingFt {
			continue
		}
		if math.Abs(float64(candidate)-currentFt) < 500 || wrongDirection(candidate, course) {
			continue
		}
		return candidate, true
	}
	return 0, false
}

// nearestOwnLevel is the level of this position's own nearest a request in
// somebody else's sky: walked back from the request toward the aircraft a
// thousand feet at a time, the first level that is this position's and right
// for the direction of flight. It gives the pilot something to fly where a
// refusal would not.
func (m *Module) nearestOwnLevel(ctx context.Context, input contract.Input, requestedFt int, course flightCourse) (int, bool) {
	current := input.World.Ownship.AltitudeFtMSL
	step := -1000
	if float64(requestedFt) < current {
		step = 1000
	}
	for level := requestedFt + step; ; level += step {
		if (step < 0 && float64(level) < current+500) || (step > 0 && float64(level) > current-500) {
			return 0, false
		}
		if wrongDirection(level, course) {
			continue
		}
		if _, elsewhere := m.elsewhere(ctx, input, level); !elsewhere {
			return level, true
		}
	}
}

// lower answers an arrival asking to come down without naming a level.
//
// This position has already planned that descent, so the pilot is not asked for
// a level. Where the descent is due it is given now. Where it is not, the pilot
// is told how far until it is, "expect descent in one five miles" (FAA JO
// 7110.65 4-5-7). An aircraft already descending via its arrival hears that
// clearance again.
//
// An aircraft with no plan behind it (not an arrival, nothing of this
// position's below, no published arrival or profile to measure) is not answered
// here, and is asked what level it wants.
func (m *Module) lower(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	callsign := input.Flight.Callsign
	if state.DescendVia && state.Arrival != "" {
		outcome, err := rec.speak(input, contract.CategoryInstruction,
			descendViaWords(callsign, state.Arrival, state.DescendViaLanding))
		return outcome, true, err
	}
	if state.ViaSuspended {
		// Stopped on the arrival for traffic. Clear, the arrival is given
		// back; not yet, the pilot hears why and what to keep doing.
		if outcome, cleared, err := m.descendVia(ctx, rec, state, input); cleared || err != nil {
			return outcome, cleared, err
		}
		if state.Assigned != nil {
			held := heldByTraffic
			if m.viaOverGround(ctx, state, input) {
				held = heldByTerrain
			}
			outcome, err := rec.speak(input, contract.CategoryAdvisory,
				unableLowerWords(held, callsign, state.Assigned.AltitudeFt, input.Station.Standard()))
			return outcome, true, err
		}
	}
	if plan, planned := m.planArrival(ctx, input); planned && !state.ViaCancelled {
		if plan.dueInNM <= 0 {
			return m.descendVia(ctx, rec, state, input)
		}
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			expectDescentWords(callsign, plan.dueInNM))
		return outcome, true, err
	}
	if plan, planned := m.profileDescent(ctx, state, input); planned {
		if plan.dueInNM <= 0 {
			return m.descend(ctx, rec, state, input)
		}
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			expectDescentWords(callsign, plan.dueInNM))
		return outcome, true, err
	}
	if state.WantedOverGround && state.Assigned != nil {
		// Brought down as far as the ground ahead allows. The rest is given
		// without being asked for again.
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			unableLowerWords(heldByTerrain, callsign, state.Assigned.AltitudeFt, input.Station.Standard()))
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// elsewhere reports whether a level belongs to another controller's airspace,
// and who they are. With no boundary to read it answers no.
//
// The level is compared with this position, not with the sky the aircraft is
// in. A departure is handed up before the terminal boundary (FAA JO 7110.65
// 5-4-5), so a centre works it while it is still inside the terminal's volume,
// and the levels above are the centre's own.
//
// Another of this centre's own positions is not elsewhere. Its low sectors and
// its sky above FL180 are one facility: the sector gives the level and hands
// the aircraft up on the way (ahead), before it reaches the floor above.
//
// Nor is the centre an aircraft is still leaving. It is handed over before the
// boundary, so at the check-in the whole column over it is still the last
// centre's. The level is asked about where the aircraft is going.
func (m *Module) elsewhere(ctx context.Context, input contract.Input, altitudeFt int) (string, bool) {
	there, thereKnown := m.owner(ctx, input, float64(altitudeFt))
	if !thereKnown || mine(there, input) || sameCentre(there, input) {
		return "", false
	}
	here, hereKnown := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	if !hereKnown || there.ID == here.ID || oneCentre(there, here) {
		// The aircraft is already in that sky at its own level, so its owner is
		// no reason to refuse this one.
		return "", false
	}
	if !mine(here, input) && !sameCentre(here, input) && m.oursAhead(ctx, input, altitudeFt) {
		return "", false
	}
	return spokenPosition(m.calledAs(ctx, there)), true
}

// oursAhead reports a level that is this centre's on the aircraft's track
// within handoffLead, whoever's it is over the aircraft now.
func (m *Module) oursAhead(ctx context.Context, input contract.Input, altitudeFt int) bool {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if ownship.GroundspeedKts <= 0 || !ownshipPosition.Usable() {
		return false
	}
	for _, lead := range handoffLead {
		there := ownship.Ahead(lead)
		latitude, longitude := there.LatitudeDeg, there.LongitudeDeg
		if station, found := m.ownerAt(ctx, input, latitude, longitude, float64(altitudeFt)); found &&
			(mine(station, input) || sameCentre(station, input)) {
			return true
		}
	}
	return false
}

// arrivingDescent is a descent for an aircraft coming in to land, which the
// direction-of-flight rule does not govern (FAA JO 7110.65 4-5-3): an arrival
// is stepped down toward its field through whatever level it needs.
func (m *Module) arrivingDescent(ctx context.Context, input contract.Input, requestedFt int) bool {
	if float64(requestedFt) >= input.World.Ownship.AltitudeFtMSL {
		return false
	}
	_, field, _ := m.arrival(ctx, input)
	return field.ICAO != "" && within(input.World.Ownship, field, arrivalRangeNM)
}

// departureHandoff and approachHandoff are the coordinations a terminal
// position sends when it gives an aircraft to the centre. Approach hands up
// too: an aircraft climbing out under it, or one it worked across its area.
const (
	departureHandoff = "departure.handoff"
	approachHandoff  = "approach.handoff"
)

// handedUpToHere reports an aircraft the terminal controller below has already
// given this position.
//
// A departure is transferred before it reaches the boundary, not after (FAA JO
// 7110.65 5-4-5), so it checks in while still climbing through the top of the
// terminal area. Sending it back to the controller that just handed it over
// would loop.
func handedUpToHere(state State, owner contract.StationView) bool {
	if owner.Role != contract.RoleDeparture && owner.Role != contract.RoleApproach {
		return false
	}
	return state.LastCoordination == departureHandoff || state.LastCoordination == approachHandoff
}

// departingFrom is the position a departure climbing out of a tower's airspace
// belongs with, where the smallest volume over it is the tower's.
//
// The tower's zone contains every aircraft climbing out of its field for the
// first few miles. An aircraft calling this centre from there is a departure
// that skipped Departure, and sending it back to the tower it just left would
// be wrong (FAA JO 7110.65 5-4-5 hands a departure to the controller whose sky
// it is climbing into). The strip says which field it departed, and it is sent
// to that field's Departure, or its Approach where it has no Departure. An
// aircraft that departed somewhere else is still sent to the tower; one from a
// field with neither radar position is this centre's, and departingUnderUs
// keeps it.
func (m *Module) departingFrom(ctx context.Context, input contract.Input, owner contract.StationView) contract.StationView {
	if owner.Role != contract.RoleTower || input.World.Ownship.OnGround || m.strips == nil || m.stations == nil {
		return owner
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found || !strings.EqualFold(strings.TrimSpace(strip.Facility), strings.TrimSpace(owner.Facility)) {
		return owner
	}
	for _, role := range []contract.Role{contract.RoleDeparture, contract.RoleApproach} {
		if radar, published := m.published(ctx, owner.Facility, role, input); published && radar.FrequencyHz != 0 {
			return radar
		}
	}
	return owner
}

// sayItAgain is a pilot asking for the last transmission again, and getting it.
//
// It is said in the category it was first said in, so an instruction is still
// one. A readback timer already running is left alone. Where nothing has been
// said yet, the pilot is asked for their request.
func (m *Module) sayItAgain(rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	if strings.TrimSpace(state.LastSaid) == "" {
		return rec.speak(input, contract.CategoryAdvisory, sayYourRequestWords(input.Flight.Callsign))
	}
	category := state.LastSaidCategory
	if category == "" {
		category = contract.CategoryAdvisory
	}
	return rec.speak(input, category, kept(state.LastSaid, state.LastSaidIn))
}
