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
	// saying the new one back on their way out. A replay of a real flight
	// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
	// holding a pilot on a frequency they had just been told to leave.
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
	if state.Emergency == nil && state.handedOnBy(input.Station.ID) && (heard.Doubted || interpreted == intentReadback ||
		interpreted == intentOffProcedure || interpreted == intentUnknown) {
		// Handed on, and what came back is the goodbye: the new frequency
		// said back in a form the matcher above could not read, or nothing
		// this position can place. Out of Indianapolis "One 9.7, good day"
		// for 119.7 was judged off-procedure, stood by, and handed to the
		// reasoning answer, which held the model for five minutes while the
		// pilot called Cincinnati Approach four times and heard "say again"
		// (C48). Tower has said nothing here since the CYYZ departure.
		return rec.Silent("center_handed_on")
	}
	if stillHere(state, input) && (m.backInOwnSky(ctx, state, input) || m.handoffOverHere(ctx, state, input)) {
		// Handed to another centre, and calling from this one's own sky with
		// no boundary ahead: the handoff does not stand, and this position
		// works the call. So with a handoff to a terminal whose sky is
		// nowhere near the aircraft any more.
		rec.Add(eventHandoffWithdrawn, handoffWithdrawn{At: input.Since()})
		state.withdrawHandoff()
	}
	if stillHere(state, input) && interpreted != intentDistress && interpreted != intentUrgency {
		// Handed on and calling here anyway: whatever they asked, the answer
		// is the frequency they were given, because a controller who has
		// handed an aircraft on no longer works it (C65). Kunming, having
		// handed AC21 on, took a readback and called traffic for forty
		// minutes instead.
		return m.sayHandoffAgain(ctx, rec, state, input, false)
	}
	if state.Emergency != nil {
		// An aircraft in an emergency naming a field, whatever else the call
		// was read as: "Kilo, Bravo, Uniform, Bravo", answering "say airport",
		// was heard as nothing procedural and asked its intentions again.
		switch interpreted {
		case intentDirectRequest, intentOffProcedure, intentUnknown:
			if m.saidAirport(ctx, state, input, judged) != "" {
				return m.landing(ctx, rec, state, input, judged)
			}
		}
	}
	if heard.Doubted {
		// The model read something and was not sure enough of it to act on.
		// That is a transmission in doubt rather than one this position has
		// no act for, and the two must not share an answer: reasoning over a
		// reading nobody trusted produces a confident fiction.
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}

	if interpreted != intentDistress && interpreted != intentUrgency {
		if outcome, taken, err := m.terrainAnswered(ctx, rec, state, stateVersion, input, interpreted); taken || err != nil {
			return outcome, err
		}
	}

	if interpreted != intentDistress && interpreted != intentUrgency && state.Emergency == nil {
		// Never in an emergency: an aircraft falling out of its level that says
		// so in its mayday is answered as the mayday, not given a level.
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
			// A first call naming no level is no request for one. Into
			// Chicago "Chicago Center, Air Canada 21, descend via WYNDE three
			// arrival" was answered "say requested altitude": it is the
			// check-in, reporting what the aircraft is doing (C55).
			return m.identify(ctx, rec, state, input, judged)
		}
		return m.assign(ctx, rec, state, input, judged)

	case intentDirectRequest:
		return m.direct(ctx, rec, state, input, judged)

	case intentTrafficInSight:
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))

	case intentReadback:
		if state.IdentifiedBy != input.Station.ID {
			// Nothing this position said can be read back to it yet. Out of
			// CYYZ the first call to Toronto Centre, "climb flight level three
			// seven zero, passing one seven thousand", was read as a readback
			// three times and answered "say again" each time: it is the
			// check-in, reporting the level the aircraft is climbing to (C30).
			return m.identify(ctx, rec, state, input, judged)
		}
		return m.readback(ctx, rec, state, stateVersion, input)

	case intentFrequencyChange:
		return m.frequencyChange(ctx, rec, state, input)

	case intentSayAgain:
		return m.sayItAgain(rec, state, input)

	case intentWeatherDeviation:
		return m.deviation(ctx, rec, state, input, judged)

	case intentOnCourse:
		return m.onCourse(ctx, rec, state, input, judged)

	case intentStandingBy:
		// "Stand by" is the pilot asking for the frequency to wait, and the
		// answer is silence. Into Miami it was stood by in return and then
		// answered "unable, Center has no information on that". An
		// instruction still waiting for its readback has its clock started
		// again, so the pilot is not reminded while they are busy.
		if state.Assigned != nil && !state.Assigned.ReadBack {
			return rec.Silent("center_pilot_standing_by",
				readbacks.Arm(state.Assigned.ID, input.Since()))
		}
		return rec.Silent("center_pilot_standing_by")

	case intentOffProcedure, intentUnknown:
		// Heard perfectly, and on no procedural list. "Say again" is false
		// here rather than merely unhelpful — it tells the pilot the words did
		// not arrive — so they are stood by and answered from what this
		// position holds.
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
// An enroute controller's claim on an aircraft is its airspace, so that is what
// is checked: an aircraft inside the boundary this position works is one of its
// own, and one that is not is sent to whoever does own the sky it is in rather
// than being told it has been identified here.
func (m *Module) identify(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if input.World.Ownship.OnGround {
		// An aircraft on the ground is not identified: no radar sees it on the
		// ramp, and "radar contact" tells the pilot this controller has them
		// when nothing does. Parked at Yampa Valley on 28 November, UAL762
		// asked for its IFR clearance and was answered "radar contact" (C91).
		// The call is acknowledged and nothing is taken on; the clearance at a
		// field with no tower is Delivery's, on this channel, from the ground.
		return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
	}
	contact := radarContact{}
	if altitude, ok := requestedAltitude(judged.Slot("altitude_ft")); ok {
		contact.AltitudeFt = altitude
	}

	var redirect contract.StationView
	if owner, known := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL); known && !mine(owner, input) &&
		!handedUpToHere(state, owner) && !m.climbingOut(ctx, input, owner) &&
		!m.handedHereEarly(ctx, state, input, owner) && !m.notThisArrivals(ctx, input, owner) {
		redirect = m.departingFrom(ctx, input, owner)
		if redirect.FrequencyHz == input.Station.FrequencyHz {
			// Its departure seat is this channel: this controller.
			redirect = contract.StationView{}
		}
	}
	if owner := redirect; owner.ID != "" {
		words := contactWords(callsign, spokenPosition(m.calledAs(ctx, owner)), owner.FrequencyHz, input.Station.Standard())
		// A radar position is asked first, and the pilot stood by meanwhile.
		// One that refuses would have sent them straight back here: Toronto
		// Center answered ACA122's first call "contact Montreal Center", and
		// Montreal had just handed it over. Refused, the aircraft is this
		// position's, and the check-in goes on below.
		outcome, handled, proceed, err := m.offerFirst(ctx, rec, state, input, owner, words, true)
		if handled || err != nil {
			return outcome, err
		}
		if proceed {
			return m.handOver(ctx, rec, state, input, owner, contract.PhraseOf(words))
		}
	}

	// Identified here already, and calling again: the pilot did not hear the
	// answer or is not sure of it. Montreal said "radar contact" three times
	// in a minute to one aircraft. It is said once; after that the pilot
	// hears what is still owed to them, or a roger.
	if state.IdentifiedBy != "" && state.IdentifiedBy == input.Station.ID {
		// A level named by an aircraft this position already has, and not the
		// level it is at, is not a report of it. Out of Montreal "request
		// flight level 370" came through the transcriber as "Perquas, flying
		// level 370" from an aircraft at twelve thousand, was read as a
		// check-in, and was answered "roger" — which a pilot hears as granted.
		// It is the request it sounds like, and goes through every rule a
		// request does.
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
	contact.Station = input.Station.ID
	rec.Add(eventRadarContact, contact)
	if heading, reported := reportedHeading(judged.Slot("heading")); reported && state.OnVector == nil {
		// "Flying heading two seven zero to avoid traffic": a vector somebody
		// else gave, which is this position's to end now (C54).
		rec.Add(eventVectorTaken, OnVector{HeadingDeg: heading, From: "pilot"})
	}
	if unconfirmed := state.Assigned; unconfirmed != nil && !unconfirmed.ReadBack && unconfirmed.Text != "" {
		// An instruction the last position gave and never heard back. The
		// check-in may report something else — "descend via WYNDE three" for
		// "cross WYNDE at and maintain one zero thousand" — and the position
		// now working the aircraft says what stands (C55).
		return rec.instruct(input, contract.CategoryInstruction,
			together(callsign, radarContactWords(callsign, input.Station.Standard()), unconfirmed.Words()),
			contract.Identified(unconfirmed.elements(input)...),
			readbacks.Arm(unconfirmed.ID, input.Since()))
	}

	// Radar contact, and the rest of the climb in the same breath where the
	// strip says one is owed. The clearance told this pilot to expect their
	// filed level some minutes after departure and this is the position that
	// keeps that promise; making them ask for it is making them chase a
	// clearance they were already given.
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
			// "Radar contact" alone left AC21 at twelve thousand under DAL114
			// with nothing said about its filed FL400. The refusal is said the
			// way a request for the level would have been answered.
			return rec.instruct(input, contract.CategoryAdvisory,
				together(callsign, identified, unableTrafficWords(callsign, wanted, 0, true, input.Station.Standard())),
				contract.Identified())
		}
		return rec.instruct(input, contract.CategoryAdvisory, identified, contract.Identified())
	}
	// The assignment is the level alone. Kept with the identification in front
	// of it, every later repeat of the level said "radar contact" again: flown
	// out of Toronto, four requests for FL330 each got "radar contact" back.
	assignment := owedAssignment(input, cruise, wanted, expect)
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	// An instruction rather than an advisory now, because half of it is one and
	// the level has to come back.
	return rec.instruct(input, contract.CategoryInstruction, together(callsign, identified, assignment.Words()), contract.Identified(assignment.elements(input)...),
		readbacks.Arm(assignment.ID, input.Since()))
}

// owedAssignment is the level climbing owes an aircraft, in the words that fit
// it: the level itself, the top of this position's sky, or part of the way to
// one that traffic holds.
func owedAssignment(input contract.Input, cruise, wanted int, expect string) Assignment {
	callsign, standard := input.Flight.Callsign, input.Station.Standard()
	climb := float64(cruise) > input.World.Ownship.AltitudeFtMSL
	words := altitudeWords(callsign, cruise, climb, standard)
	if expect != "" {
		// The top of this position's sky, and who gives the rest (C87).
		words = nearestLevelWords(callsign, nil, cruise, true, expect, standard)
	}
	if wanted > 0 {
		words = partWayWords(callsign, cruise, climb, standard)
	}
	return Assignment{ID: input.TransmissionID(), AltitudeFt: cruise, Phrase: contract.PhraseOf(words)}
}

// assign is a pilot asking for a level.
//
// Two rules decide it and both come from outside this package. The published
// boundary says whether the level is this controller's to give, and FAA JO
// 7110.65 4-5-2 says whether it is the right one for the direction the aircraft
// is going. Neither is a preference: a level in somebody else's airspace is
// theirs to assign, and a wrong-direction level is one the aircraft would be
// flying against everybody coming the other way.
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
	// 7110.65 4-3-2e). A refusal with nothing in it is kept for when there is
	// nothing to give (C87).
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
	// 4-5-1). At CYYZ Toronto Centre gave AC21 and then DAL114, four miles in
	// trail on one route, both FL400, and they levelled off together. Nor a
	// descent off the published route into the ground (terrain.go).
	if partial, held := m.clearLevel(ctx, state, input, level); held != heldByNothing {
		// Owed is this position's own level, never the one it has just said
		// is somebody else's or the wrong way.
		rec.Add(eventAltitudeRefused, altitudeRefused{AltitudeFt: level, Reason: string(held), Owed: true})
		text := unableForNowWords(held, callsign, level, partial, climbing, input.Station.Standard())
		if partial == 0 {
			return rec.speak(input, contract.CategoryAdvisory, text)
		}
		assignment := Assignment{ID: input.TransmissionID(), AltitudeFt: partial, Phrase: contract.PhraseOf(text)}
		rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
		return rec.instruct(input, contract.CategoryInstruction, text, assignment.elements(input),
			readbacks.Arm(assignment.ID, input.Since()))
	}

	assignment := Assignment{
		ID: input.TransmissionID(), AltitudeFt: level,
		Phrase: contract.PhraseOf(nearestLevelWords(callsign, why, level, climbing, expect, input.Station.Standard())),
	}
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	return rec.instruct(input, contract.CategoryInstruction, assignment.Words(), assignment.elements(input),
		readbacks.Arm(assignment.ID, input.Since()))
}

// rightDirection is the level for the direction of flight nearest a
// wrong-direction request, in the direction the pilot asked to go (FAA JO
// 7110.65 4-5-2, C87).
//
// Below FL410 the table alternates by a thousand feet, so the level either
// side of a wrong one is right. The one that is still a change the same way is
// preferred: asked for FL360 eastbound from FL300, FL350 is still a climb,
// which is what Center already gives a wrong-direction cruise on check-in
// (C68). Where that one is no change at all — asked for FL360 from FL350 —
// it is the level beyond, FL370. A level the table does not cover, or no
// change from where the aircraft is, is not found.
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
// for the direction of flight (C87).
//
// Departure found the same dead end (P51): "unable higher, expect higher from
// Atlanta Center" gave a pilot nothing to fly, and the pilot left the
// frequency. A low sector asked for the flight levels gives what it owns and
// says who gives the rest; Center's own lookahead (ahead) hands the aircraft on
// before the boundary, so the frequency follows.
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
// This position has already planned that descent, so the question has an
// answer and "say requested altitude" is not it. Into Vancouver, "requests
// lower altitude" and then "expecting lower altitude" were each answered "say
// requested altitude" a minute before Center cleared the aircraft to descend
// via its arrival on its own. Where the descent is due it is given now;
// where it is not, the pilot is told how far until it is — "expect descent in
// one five miles" (FAA JO 7110.65 4-5-7) — and an aircraft already descending
// via its arrival hears that clearance again.
//
// Anything without a plan behind it — not an arrival, nothing of this
// position's below, no published arrival or profile to measure — is not
// answered here, and still gets the question.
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
		// Brought down as far as the ground ahead allows. The rest is owed, and
		// comes without being asked for again.
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			unableLowerWords(heldByTerrain, callsign, state.Assigned.AltitudeFt, input.Station.Standard()))
		return outcome, true, err
	}
	return contract.Outcome{}, false, nil
}

// elsewhere reports whether a level belongs to another controller's airspace,
// and who they are. With no boundary to read it answers no: a console that
// cannot see one has no basis to refuse.
//
// The level is compared with this position, not with the sky the aircraft is
// in. A departure is handed up before the terminal boundary (FAA JO 7110.65
// 5-4-5), so a centre works it while it is still inside the terminal's volume,
// and every level above it is the centre's own. Out of Toronto at twelve
// thousand feet DAL114 asked Toronto Centre for flight level 400 and heard
// "unable, expect it from Toronto Center" — the terminal's sky and Toronto's
// compared with each other — and the filed level was never offered on
// check-in for the same reason.
//
// Another of this centre's own positions is not elsewhere. A centre's low
// sectors and its sky above FL180 are one facility, and a climb out of one
// into the other is coordinated inside it: the sector gives the level and
// hands the aircraft up on the way (ahead), before it reaches the floor above.
// Read as somebody else's sky, every check-in to Minneapolis's low sectors
// heard "climb and maintain one seven thousand, expect higher from
// Minneapolis Center" from Minneapolis Center.
//
// Nor is the centre an aircraft is still leaving. It is handed over before the
// boundary (5-4-5), so at the check-in the whole column over it is the last
// centre's, and that column's low sector and the sky above are two positions.
// Read as a boundary, they made Toronto Center tell ACA181, four miles short
// of it and cleared to FL360 by Montreal, "climb and maintain one six
// thousand, expect higher from Montreal Center" (C100). The level is asked
// about where the aircraft is going.
func (m *Module) elsewhere(ctx context.Context, input contract.Input, altitudeFt int) (string, bool) {
	there, thereKnown := m.owner(ctx, input, float64(altitudeFt))
	if !thereKnown || mine(there, input) || sameCentre(there, input) {
		return "", false
	}
	here, hereKnown := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	if !hereKnown || there.ID == here.ID || oneCentre(there, here) {
		// The aircraft is already in that sky at its own level: whoever owns it
		// is not a reason this level is any different from the one it is at.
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
// direction-of-flight rule does not govern (FAA JO 7110.65 4-5-3): the levels
// are for aircraft cruising past each other, and an arrival is stepped down
// toward its field through whatever level the arrival needs. Flown into
// Montreal, "request flight level two two zero" was refused as a wrong-direction
// altitude sixty miles from the destination.
func (m *Module) arrivingDescent(ctx context.Context, input contract.Input, requestedFt int) bool {
	if float64(requestedFt) >= input.World.Ownship.AltitudeFtMSL {
		return false
	}
	_, field, _ := m.arrival(ctx, input)
	return field.ICAO != "" && within(input.World.Ownship, field, arrivalRangeNM)
}

// departureHandoff is the coordination a terminal departure position sends when
// it gives a climbing aircraft to the centre.
// The terminal positions' handoffs to a centre. Approach hands up too: an
// aircraft climbing out under it, or one it worked across its area, and off
// Vancouver Victoria Approach handed ACA252 to Center climbing through 13,000.
const (
	departureHandoff = "departure.handoff"
	approachHandoff  = "approach.handoff"
)

// handedUpToHere reports an aircraft the terminal controller below has already
// given this position.
//
// A departure is transferred before it reaches the boundary, not after (FAA JO
// 7110.65 5-4-5), so it checks in while still climbing through the top of the
// terminal area. Sending it back to the controller that just handed it over is
// a loop: out of Ottawa at 11,700 feet, "Montreal Centre, AC21 with you" was
// answered "contact Ottawa/Gatineau Approach". The receiving controller takes
// the aircraft it was handed and it climbs on into this airspace.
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
// first few miles, and the tower is the position that just handed it on: an
// aircraft calling this centre from there is a departure that skipped
// Departure, and it belongs with Departure (FAA JO 7110.65 5-4-5 hands a
// departure to the controller whose sky it is climbing into). Out of Ottawa at
// 2,500 feet, "Montreal Centre" was answered "contact Ottawa Tower one one
// eight point eight" — back to the position the aircraft had just left. The
// strip says which field the aircraft departed; that field's own Departure is
// the answer, or its Approach where it has no Departure. An aircraft departing
// somewhere else still hears the tower; one from a field with neither is this
// centre's, and departingUnderUs keeps it.
func (m *Module) departingFrom(ctx context.Context, input contract.Input, owner contract.StationView) contract.StationView {
	if owner.Role != contract.RoleTower || input.World.Ownship.OnGround || m.strips == nil || m.stations == nil {
		return owner
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found || !strings.EqualFold(strings.TrimSpace(strip.Facility), strings.TrimSpace(owner.Facility)) {
		return owner
	}
	for _, role := range []contract.Role{contract.RoleDeparture, contract.RoleApproach} {
		if radar, published := m.published(ctx, owner.Facility, role, input.World.Ownship); published && radar.FrequencyHz != 0 {
			return radar
		}
	}
	return owner
}

// sayItAgain is a pilot asking for the last transmission again, and getting it.
//
// Into Vancouver, "repeat last transmission please" right after the handoff
// was heard perfectly and placed on no list, so it was stood by and sent to the
// answering model — and the frequency the pilot had asked to hear again was a
// minute away. A controller repeats it. Said in the same category it was said
// in the first time, so an instruction is still one; its readback timer, if it
// had one, is still running from when it was issued and is left alone.
//
// Nothing said yet is nothing to repeat, and that is "say your request".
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
