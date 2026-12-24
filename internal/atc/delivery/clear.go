package delivery

import (
	"context"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func (*Module) establishContact(rec *recorder, state State, input contract.Input) {
	if state.ContactEstablished {
		return
	}
	rec.Add(eventContactEstablished, contactEstablished{Callsign: input.Flight.Callsign})
}

// clear turns a request into a clearance, or into the question Delivery has to
// ask before it can issue one.
func (m *Module) clear(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan, input contract.Input, judged judgement, rules Rules) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	judged = m.heldDestination(ctx, state, filed, input, judged)
	if repeats(state.Clearance, rules, judged) && !m.departureChanged(ctx, state, filed, input) &&
		!m.departureNowAvailable(ctx, state.Clearance, filed, input) &&
		!m.departureOffRunway(ctx, state.Clearance, input) {
		// The pilot is asking again for what they already have. Reading the
		// same clearance back to them is the right answer; issuing a second one
		// with a second code is not.
		existing := *state.Clearance
		rec.awaiting(input, pendingReadbackPrompt, nil)
		return rec.instruct(input, categoryFor(existing.Rules), readdress(callsign, existing.words()), existing.elements())
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return rec.noField(input, issue)
	}
	// Recorded before anything is issued, because every element that follows is
	// decided under it — including what the pilot will have to read back.
	profile := recordProfile(rec, state, field)

	// And before any of it is composed, whether this is an aircraft departing
	// this field at all. Everything below is built out of the field: its runway
	// in use, its altimeter, its Ground channel. None of that is about somebody
	// who is airborne or standing on another airport.
	if where, distance := placed(field, input); !where.clears() {
		return m.ineligible(ctx, rec, input, field, where, distance)
	}

	// The code before anything else that would have to be unwound: a clearance
	// is issued to a code, and a facility with none left has no clearance to
	// issue rather than a clearance with a gap in it.
	standingCode := ""
	if state.Clearance != nil {
		standingCode = state.Clearance.Squawk
	}
	code, held, issue := m.squawk(ctx, input, standingCode)
	if issue != "" {
		rec.Add(eventCodeUnreserved, codeUnreserved{Code: code, Reason: issue})
	}
	if !held {
		return rec.speak(input, contract.CategoryAdvisory, standByWords(callsign))
	}

	// Changing which rules a flight leaves under is not an amendment to a
	// clearance, it is the end of one and the start of something else. A pilot
	// giving up an IFR clearance to go VFR has cancelled it, and 4-2-10 b has
	// that acknowledged rather than absorbed into the next sentence.
	converting := state.Clearance != nil && state.Clearance.Rules != rules
	if converting {
		previous := *state.Clearance
		rec.Add(eventCancelled, cancelled{
			Held: true, ID: previous.ID, Rules: string(previous.Rules),
		})
		rec.Add(eventClearanceWithdrawn, clearanceWithdrawn{
			ID: previous.ID, Reason: "rules_changed",
		})
	}

	clearance := Clearance{
		ID: input.TransmissionID(), Rules: rules, IssuedAt: input.Since(),
		Squawk: code,
		// Replacing something the aircraft already holds is an amendment and is
		// said as one (4-2-5). repeats has already answered the case where they
		// are asking for what they have, so anything reaching here with a
		// clearance of the same kind in force is a different one. A conversion
		// is not an amendment: they are not being given a changed version of
		// what they had.
		Amended: state.Clearance != nil && !converting,
	}
	flightLevel := false
	if rules == RulesVFR {
		clearance.VFR = vfrKind(judged)
		if asked := normalizeICAO(judged.Slot("destination_icao")); asked != "" {
			// Not a clearance limit — nobody is cleared anywhere VFR — but it
			// is what the flight is, and every position after this one works
			// from that rather than from a code.
			if airport, _, problem := m.resolve(ctx, asked); problem == "" {
				clearance.DestinationICAO = airport.ICAO
				clearance.Destination = strings.TrimSpace(airport.Name)
			}
		}
	}
	if clearance.VFR.leavingTheArea() {
		// An aircraft staying in the circuit is not going to Departure, and
		// naming a controller they will never call is one more thing to get
		// wrong on a busy frequency.
		clearance.DepartureFrequencyHz = m.channelFor(ctx, input, contract.RoleDeparture)
	}
	if rules == RulesIFR {
		request, unplaceable, problem := m.assemble(ctx, state, filed, input, judged, rules)
		switch {
		case problem != "":
			return rec.noField(input, problem)
		case unplaceable != "":
			// They named a field this dataset does not have. Everything else
			// they said is still noted, so answering does not cost them the
			// altitude they gave in the same breath.
			return ask(rec, input, request, unknownDestinationWords(callsign, unplaceable))
		case request.destinationICAO == "":
			return ask(rec, input, request, sayDestinationWords(callsign))
		case request.altitudeFt == 0:
			// Delivery assigns no altitude of its own. Which level is available
			// is a traffic and procedure decision, and the console holds
			// neither, so the only altitude it will issue is the one the pilot
			// asked for.
			return ask(rec, input, request, sayAltitudeWords(callsign))
		}
		destination, _, problem := m.resolve(ctx, request.destinationICAO)
		if problem != "" {
			return rec.noField(input, problem)
		}
		clearance.DestinationICAO = destination.ICAO
		clearance.Destination = strings.TrimSpace(destination.Name)
		clearance.AltitudeFt = request.altitudeFt
		clearance.DestinationFrom = request.destinationFrom
		clearance.AltitudeFrom = request.altitudeFrom
		clearance.Route = request.route
		clearance.RouteNone = request.routeNone
		flightLevel = field.FlightLevel(float64(request.altitudeFt))

		// The departure procedure, which is the third item of a clearance and
		// the one this console never had (4-2-1 c, 4-3-2 c.4a).
		// The pilot's own choice first, when they made one and it can still be
		// flown (D66).
		procedure, transition, runway, why := m.departureFor(ctx, field, input, filed, state)
		if channel := m.runwayDepartureFrequency(ctx, input); channel != 0 {
			clearance.DepartureFrequencyHz = channel
		}
		clearance.Departure = procedure.Ident
		clearance.DepartureTransition = transition
		clearance.DepartureNone = why
		// A departure that ends in a radar vector segment publishes no climb to
		// carry. The file says so outright: CYOW4's legs are a VA to 780 feet
		// and then a VM, which is "and then ATC will tell you". A profile that
		// lets the SID supply the altitude has nothing to take from one, and a
		// clearance that stays silent leaves the aircraft cleared to nothing —
		// which is what the live flight got, and why nobody downstream would
		// give it a level either. 4-3-2 e.5 issues these with an altitude.
		clearance.PublishedClimb = clearance.Departure != "" && profile.SIDCarriesClimb &&
			!procedure.RadarVectored
		// Which altitude sentence this clearance carries is a fact about the
		// procedure. A departure with a radar vector segment takes "climb and
		// maintain"; one with published crossing restrictions and no vector
		// takes "climb via SID", and saying the first over the second cancels
		// the restrictions it publishes (4-3-2 e.5 note 2).
		clearance.ClimbVia = clearance.Departure != "" &&
			!clearance.PublishedClimb && !procedure.RadarVectored
		if clearance.ClimbVia && profile.ClimbViaToLevel {
			// ICAO flies the restrictions to a level this position gives.
			clearance.ClimbVia, clearance.ClimbViaTo = false, true
		}

		// How high this facility may actually clear them. Only where the
		// clearance is carrying an altitude of its own: under climb-via the
		// chart assigns the levels and under a published climb the SID does,
		// and holding an aircraft down against either would amend a procedure
		// this position did not read.
		if !clearance.ClimbVia && !clearance.PublishedClimb {
			clearance.InitialFt, clearance.InitialFrom = m.initialAltitude(ctx, field, input,
				clearance.AltitudeFt, publishedStop(procedure, runway, transition))
			clearance.InitialFlightLevel = clearance.InitialFt > 0 &&
				field.FlightLevel(float64(clearance.InitialFt))
			if clearance.ClimbViaTo {
				// The SID is flown to the level it tops out at, which no
				// cleared level may be below: out of Tokyo BEKL4B ends at or
				// above FL170 at BEKLA, and nothing else is published to stop
				// it lower. The level asked for is then the one to expect.
				if top := publishedTop(procedure, runway, transition); top > 0 &&
					top < clearance.AltitudeFt && top > clearance.InitialFt {
					clearance.InitialFt = top
					clearance.InitialFlightLevel = field.FlightLevel(float64(top))
				}
				if clearance.InitialFt == 0 {
					// Nothing holds it lower: the level is the one asked for.
					clearance.InitialFt, clearance.InitialFlightLevel = clearance.AltitudeFt, flightLevel
				}
			}
		}
	}

	clearance.FlightLevel = flightLevel
	if rules == RulesIFR && !m.released(ctx, input) {
		// Nobody at this field puts aircraft on the runway, so the clearance
		// carries its own limit rather than standing until somebody says
		// otherwise.
		clearance.VoidAt = input.Since().Add(voidWindow)
	}
	// "Advise you have information Bravo", where there is a letter to have and
	// the pilot has not said they have it. Never where the field broadcasts
	// nothing, and never where this console cannot see whether it does.
	clearance.Information, clearance.AdviseInformation =
		m.advise(ctx, input, contract.NormalizeInformationLetter(judged.Slot("information")))
	clearance.Standard = field.Standard()
	words := departureWords(callsign, clearance, flightLevel, m.pressure(ctx, input))
	if converting {
		// Said first, because the pilot has to know the clearance they wrote
		// down is gone before they are told what replaces it.
		words = joined(" ", address(callsign, line("cancellation_received")),
			unaddressed(callsign, words))
	}
	clearance.issue(words)
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	var timers []contract.TimerChange
	if !clearance.VoidAt.IsZero() {
		timers = append(timers, voidTimer(clearance.ID, clearance.VoidAt))
	}
	// An amendment replaces a clearance the aircraft already holds, so its
	// failure has to put that one back rather than leave the pilot with
	// nothing. A first clearance has nothing to go back to.
	if state.Clearance != nil {
		held := *state.Clearance
		rec.awaiting(input, pendingReplacement, &held)
	} else {
		rec.awaiting(input, pendingClearance, nil)
	}
	return rec.instruct(input, categoryFor(rules), clearance.words(), clearance.elements(), timers...)
}

// departureNowAvailable reports that a clearance which went out without a SID
// can be made complete from the facts available now.
//
// This is deliberately only a gate on the repeat fast path. Navdata is an
// immutable dataset while a console runs, but a parser fix activates a new one
// while flight state survives in Redis. Repeating the old text forever would
// make the fixed dataset unreachable until the pilot ended the flight. The
// ordinary clear path below still makes and records the actual decision.
func (m *Module) departureNowAvailable(ctx context.Context, standing *Clearance, filed contract.FlightPlan, input contract.Input) bool {
	if standing == nil || standing.Rules != RulesIFR || standing.Departure != "" ||
		standing.DepartureNone == "" || strings.TrimSpace(filed.Route) == "" {
		return false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return false
	}
	procedure, _, _, _ := m.departure(ctx, field, input, filed)
	return procedure.Ident != ""
}

// departureOffRunway is a clearance whose departure procedure is not flown
// off the runway in use any more: the field turned round after it was issued
// (#1230). The SID serves the runway it was assigned for, and an aircraft
// holding one for a runway nobody is departing would fly it from the wrong
// end. It is amended (4-2-5) onto the departure for the runway now in use, or
// onto none where nothing serves it.
func (m *Module) departureOffRunway(ctx context.Context, standing *Clearance, input contract.Input) bool {
	if standing == nil || standing.Rules != RulesIFR || standing.Void || standing.Departure == "" {
		return false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return false
	}
	procedure, found := publishedSID(field, standing.Departure)
	if !found {
		return false
	}
	runway, why := m.runwayInUse(ctx, input)
	if why != "" {
		return false
	}
	return !procedure.Serves(runway)
}

// assembled is the clearance the pilot is asking for, as it stands after this
// transmission.
//
// The two halves are separate on purpose. `said` is the pilot's own answers and
// the only part that is written down, because the filed plan is read again on
// every turn and storing a value off it would make the strip look like
// something they told the controller. The resolved elements below it are what
// the clearance would actually be issued with.
type assembled struct {
	said            Request
	destinationICAO string
	altitudeFt      int
	destinationFrom Source
	altitudeFrom    Source
	// route is what the pilot filed, when a usable plan was read. Empty means
	// no route element can be issued, and why is in routeNone.
	route     string
	routeNone string
}

// assemble is everything the pilot has asked for, newest first.
//
// What they say now beats what they said a moment ago, which beats what they
// filed. Each is more recent than the last, and a plan is only ever the
// intention somebody had before they keyed the microphone.
//
// The second return is an identifier they said that names no field in this
// dataset; the third is a reason this controller could not look one up at all.
func (m *Module) assemble(ctx context.Context, state State, filed contract.FlightPlan, input contract.Input, judged judgement, rules Rules) (assembled, string, string) {
	request := assembled{said: Request{Rules: rules, AskedAt: input.Since()}}
	if pending := state.openRequest(input.Since()); pending != nil && pending.Rules == rules {
		request.said.DestinationICAO = pending.DestinationICAO
		request.said.AltitudeFt = pending.AltitudeFt
	}

	// The altitude is taken first because the two elements are independent, and
	// an identifier this dataset cannot place must not cost the pilot the level
	// they said in the same breath.
	if altitude, given := requestedAltitude(judged); given {
		request.said.AltitudeFt = altitude
	}
	if icao := normalizeICAO(judged.Slot("destination_icao")); icao != "" {
		airport, spoken, problem := m.resolve(ctx, icao)
		switch problem {
		case "":
			request.said.DestinationICAO = airport.ICAO
		case "unknown":
			return request, spoken, ""
		default:
			return request, "", problem
		}
	}

	request.destinationICAO = request.said.DestinationICAO
	request.altitudeFt = request.said.AltitudeFt
	if request.destinationICAO != "" {
		request.destinationFrom = SourceSpoken
	}
	if request.altitudeFt != 0 {
		request.altitudeFrom = SourceSpoken
	}

	// What the pilot filed, for whatever they have still not said. It answers
	// the questions this controller would otherwise ask, and it answers them
	// the way a real one is answered: off the strip, in advance, in the pilot's
	// own writing. It was read once for this turn, before the turn was even
	// decided to be about this flight.
	if why := planIsNotThisDeparture(filed, input.Station.Facility); why != "" {
		// Somebody else's plan, or an earlier leg of this one. A strip belongs
		// to a departure from a particular field, and reading one that does not
		// is how an aircraft is cleared to where it went yesterday.
		request.routeNone = why
		return request, "", ""
	}
	if request.destinationICAO == "" && filed.Destination != "" {
		if airport, _, problem := m.resolve(ctx, filed.Destination); problem == "" {
			// A plan filed for a field this dataset does not have is left
			// alone: asking is better than clearing an aircraft to somewhere
			// the console cannot place.
			request.destinationICAO = airport.ICAO
			request.destinationFrom = SourceFiled
		}
	}
	if request.altitudeFt == 0 && filed.CruiseAltitudeFt > 0 {
		// Still the altitude the pilot asked for, which is the only kind this
		// controller issues. They asked for it when they filed.
		request.altitudeFt = int(filed.CruiseAltitudeFt)
		request.altitudeFrom = SourceFiled
	}
	if request.route = strings.TrimSpace(filed.Route); request.route == "" {
		request.routeNone = "nothing_filed"
	}
	return request, "", ""
}

// ask puts a question to the pilot and writes down what they have answered so
// far, so the next answer joins this one instead of replacing it.
func ask(rec *recorder, input contract.Input, request assembled, words contract.Words) (contract.Outcome, error) {
	rec.Add(eventRequestNoted, requestNoted{Request: request.said})
	return rec.speak(input, contract.CategoryAdvisory, words)
}

// detail is the pilot answering a question this controller asked.
//
// It means nothing on its own. An identifier or a level with no request behind
// it is a fragment of something Delivery never heard the start of, and deciding
// which clearance it belongs to is how an aircraft is cleared somewhere nobody
// asked for.
func (m *Module) detail(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan, input contract.Input, judged judgement) (contract.Outcome, error) {
	pending := state.openRequest(input.Since())
	if pending == nil {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	return m.clear(ctx, rec, state, filed, input, judged, pending.Rules)
}

// categoryFor is what kind of transmission each departure is.
//
// An IFR clearance is a clearance. A VFR departure is not: it is a code and a
// channel, and nothing in it says a pilot may leave the ground, because the
// runway belongs to Tower.
func categoryFor(rules Rules) contract.TransmissionCategory {
	if rules == RulesIFR {
		return contract.CategoryClearance
	}
	return contract.CategoryInstruction
}

// repeats reports whether this request is for the clearance the aircraft
// already holds.
func repeats(existing *Clearance, rules Rules, judged judgement) bool {
	if existing == nil || existing.Rules != rules {
		return false
	}
	if existing.Void {
		// Asking again after a void time has passed is asking for a release,
		// not for the same words with a time in them that is already gone.
		return false
	}
	if asked := normalizeICAO(judged.Slot("destination_icao")); asked != "" && asked != existing.DestinationICAO {
		return false
	}
	if rules == RulesVFR {
		// Every later VFR request used to be a repeat, so a pilot who had been
		// flying circuits and now wanted to leave to the north was told they
		// already had what they were asking for. They did not: it is the same
		// code and a different flight.
		if kind := vfrKind(judged); kind != "" && kind != existing.VFR {
			return false
		}
		return true
	}
	if altitude, given := requestedAltitude(judged); given && altitude != existing.AltitudeFt {
		return false
	}
	return true
}

// filed is what this flight filed, or nothing. A flight with no plan is the
// ordinary case in a simulator and never an error: the controller works them
// anyway, by asking.
// The second return is whether one was actually read. It matters: a plan that
// has gone missing is not the same fact as a pilot who filed nothing, and a
// transient lookup failure must not look like a flight that changed its mind.
func (m *Module) filed(ctx context.Context, input contract.Input) (contract.FlightPlan, bool) {
	if m.plans == nil {
		return contract.FlightPlan{}, false
	}
	plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID)
	if err != nil || !found {
		return contract.FlightPlan{}, false
	}
	return plan, true
}

// requestedAltitude is the cruise altitude the pilot asked for, in feet.
//
// It is bounded and rounded to nothing: an altitude that is not a whole hundred
// feet inside the band aircraft actually cruise in is a transcription rather
// than a request, and Delivery asks again instead of assigning it.
func requestedAltitude(judged judgement) (int, bool) {
	raw := judged.Slot("altitude_ft")
	if raw == "" {
		return 0, false
	}
	var digits strings.Builder
	for _, char := range raw {
		if char >= '0' && char <= '9' {
			digits.WriteRune(char)
		}
	}
	feet, err := strconv.Atoi(digits.String())
	if err != nil || feet < altitudeFloorFt || feet > altitudeCeilingFt || feet%100 != 0 {
		return 0, false
	}
	return feet, true
}

// pressure is the altimeter setting for this field, or nothing at all.
//
// The observation is the simulator's own, which is the weather the pilot is
// actually flying in. An old one is worse than none: a pilot setting an
// altimeter from an hour-old report is flying at an altitude nobody assigned.
func (m *Module) pressure(ctx context.Context, input contract.Input) contract.Words {
	observation, fresh := contract.FreshObservation(ctx, m.weather, input, staleObservation)
	if !fresh {
		return nil
	}
	return spokenPressure(observation)
}

// saysGroundBack reports a transmission naming the channel this position sent
// the aircraft to.
//
// That channel and not any other. A clearance readback names the departure
// frequency too, and on 2 November one naming 125.15 was taken for the pilot
// leaving for Ground and never answered. A record from before the channel was
// kept falls back to any other channel but the clearance's departure one.
func saysGroundBack(state State, input contract.Input) bool {
	said := contract.FrequenciesSaid(input.Transcript.Text)
	for _, channel := range said {
		if state.GroundHz != 0 {
			if channel == state.GroundHz {
				return true
			}
			continue
		}
		if channel == input.Station.FrequencyHz {
			continue
		}
		if state.Clearance != nil && channel == state.Clearance.DepartureFrequencyHz {
			continue
		}
		return true
	}
	return false
}

// groundCalled is what the pilot calls the position that works ground control
// here: "Ground", or "Tower" at a field whose tower does it because the field
// publishes no Ground of its own (FAA JO 7210.3 combined positions). Into
// Hanoi, Delivery said "contact Ground one one eight point four", and 118.4
// is Noi Bai Tower: the pilot calls whoever answers on it by that name (D63).
func (m *Module) groundCalled(ctx context.Context, input contract.Input) string {
	if m.stations == nil || input.Station.Facility == "" {
		return "Ground"
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return "Ground"
	}
	for _, station := range stations {
		if station.Role != contract.RoleGround {
			continue
		}
		switch station.CombinedWith {
		case contract.RoleTower:
			return "Tower"
		case "":
			return "Ground"
		}
	}
	return "Ground"
}
