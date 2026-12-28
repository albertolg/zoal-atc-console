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
		// The pilot is asking again for what they already have, so the same
		// clearance is repeated rather than a second one issued with a second
		// code.
		existing := *state.Clearance
		rec.awaiting(input, pendingReadbackPrompt, nil)
		return rec.instruct(input, categoryFor(existing.Rules), readdress(callsign, existing.words()), existing.elements())
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return rec.noField(input, issue)
	}
	// Recorded before anything is issued, because the profile decides every
	// element that follows, including what the pilot has to read back.
	profile := recordProfile(rec, state, field)

	// Everything below is built from the field, so it applies only to an
	// aircraft on the ground at this one.
	if where, distance := placed(field, input); !where.clears() {
		return m.ineligible(ctx, rec, input, field, where, distance)
	}

	// Taken first because no clearance can be issued without a code, and nothing
	// later should have to be unwound.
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

	// Changing the flight rules cancels the standing clearance rather than
	// amending it, and 4-2-10 b has the cancellation acknowledged.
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
		// Replacing a clearance the aircraft holds is an amendment and is said as
		// one (4-2-5). Requests for the same clearance returned above, and a
		// change of flight rules is a new clearance.
		Amended: state.Clearance != nil && !converting,
	}
	flightLevel := false
	if rules == RulesVFR {
		clearance.VFR = vfrKind(judged)
		if asked := normalizeICAO(judged.Slot("destination_icao")); asked != "" {
			// A VFR departure has no clearance limit, but later positions work
			// from where the flight is going.
			if airport, _, problem := m.resolve(ctx, asked); problem == "" {
				clearance.DestinationICAO = airport.ICAO
				clearance.Destination = strings.TrimSpace(airport.Name)
			}
		}
	}
	if clearance.VFR.leavingTheArea() {
		// An aircraft staying in the circuit never calls Departure, so it is not
		// given the frequency.
		clearance.DepartureFrequencyHz = m.channelFor(ctx, input, contract.RoleDeparture)
	}
	if rules == RulesIFR {
		request, unplaceable, problem := m.assemble(ctx, state, filed, input, judged, rules)
		switch {
		case problem != "":
			return rec.noField(input, problem)
		case unplaceable != "":
			// They named a field this dataset does not have. The rest of what they
			// said is still noted, so they need not repeat it.
			return ask(rec, input, request, unknownDestinationWords(callsign, unplaceable))
		case request.destinationICAO == "":
			return ask(rec, input, request, sayDestinationWords(callsign))
		case request.altitudeFt == 0:
			// Delivery never chooses a cruise level: it comes from the pilot or
			// their filed plan.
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

		// The departure procedure (4-2-1 c, 4-3-2 c.4a). The pilot's own choice
		// comes first when it can still be flown.
		procedure, transition, runway, why := m.departureFor(ctx, field, input, filed, state)
		if channel := m.runwayDepartureFrequency(ctx, input); channel != 0 {
			clearance.DepartureFrequencyHz = channel
		}
		clearance.Departure = procedure.Ident
		clearance.DepartureTransition = transition
		clearance.DepartureNone = why
		// A departure with a radar vector segment publishes no complete climb
		// profile, so the clearance has to state an altitude itself (4-3-2 e.5).
		clearance.PublishedClimb = clearance.Departure != "" && profile.SIDCarriesClimb &&
			!procedure.RadarVectored
		// A departure with a radar vector segment takes "climb and maintain". One
		// with published crossing restrictions and no vector takes "climb via
		// SID", because "climb and maintain" would cancel those restrictions
		// (4-3-2 e.5 note 2). One that names no altitude has nothing to cancel and
		// nothing to climb to, so it takes a level too.
		clearance.ClimbVia = clearance.Departure != "" &&
			!clearance.PublishedClimb && !procedure.RadarVectored
		switch {
		case !clearance.ClimbVia:
		case profile.ClimbViaToLevel:
			// ICAO flies the restrictions to a level this position gives.
			clearance.ClimbVia, clearance.ClimbViaTo = false, true
		case namesNoAltitude(procedure, runway, transition):
			clearance.ClimbVia = false
		}

		// Limit the level to what this facility may assign, but only where the
		// clearance states an altitude of its own. Under climb-via and a
		// published climb the procedure assigns the levels.
		if !clearance.ClimbVia && !clearance.PublishedClimb {
			clearance.InitialFt, clearance.InitialFrom = m.initialAltitude(ctx, field, input,
				clearance.AltitudeFt, publishedStop(procedure, runway, transition))
			clearance.InitialFlightLevel = clearance.InitialFt > 0 &&
				field.FlightLevel(float64(clearance.InitialFt))
			if clearance.ClimbViaTo {
				// The cleared level may not be below the top of the SID, or the
				// aircraft could not fly its published restrictions. The level
				// asked for is then the one to expect.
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
		// Nobody at this field releases departures, so the clearance carries its
		// own void time.
		clearance.VoidAt = input.Since().Add(voidWindow)
	}
	// "Advise you have information Bravo" is said only where a letter is known
	// to be broadcast and the pilot has not said they have it.
	clearance.Information, clearance.AdviseInformation =
		m.advise(ctx, input, contract.NormalizeInformationLetter(judged.Slot("information")))
	clearance.Standard = field.Standard()
	words := departureWords(callsign, clearance, flightLevel, m.pressure(ctx, input))
	if converting {
		// The pilot has to hear that the old clearance is cancelled before
		// hearing what replaces it.
		words = joined(" ", address(callsign, line("cancellation_received")),
			unaddressed(callsign, words))
	}
	clearance.issue(words)
	rec.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	var timers []contract.TimerChange
	if !clearance.VoidAt.IsZero() {
		timers = append(timers, voidTimer(clearance.ID, clearance.VoidAt))
	}
	// If an amendment is not delivered, the clearance it replaced has to be
	// restored. A first clearance has nothing to go back to.
	if state.Clearance != nil {
		held := *state.Clearance
		rec.awaiting(input, pendingReplacement, &held)
	} else {
		rec.awaiting(input, pendingClearance, nil)
	}
	return rec.instruct(input, categoryFor(rules), clearance.words(), clearance.elements(), timers...)
}

// departureNowAvailable reports that a clearance issued without a SID could now
// be given one. The dataset can change while flight state survives in Redis,
// and repeating the standing clearance would keep the old gap. It only bypasses
// the repeat path: clear makes and records the actual decision.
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

// departureOffRunway reports that the runway in use has changed and the
// clearance's departure procedure does not serve the new one. The clearance is
// then amended (4-2-5) onto a departure for the runway now in use, or onto none
// where nothing serves it.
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
// Only `said`, the pilot's own answers, is stored. The filed plan is read again
// on every turn, and storing values from it would make them look spoken. The
// other fields are what the clearance would be issued with.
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

// assemble is everything the pilot has asked for, newest first: what they say
// now beats what they said earlier, which beats what they filed.
//
// The second return is an identifier they said that names no field in this
// dataset; the third is a reason this controller could not look one up at all.
func (m *Module) assemble(ctx context.Context, state State, filed contract.FlightPlan, input contract.Input, judged judgement, rules Rules) (assembled, string, string) {
	request := assembled{said: Request{Rules: rules, AskedAt: input.Since()}}
	if pending := state.openRequest(input.Since()); pending != nil && pending.Rules == rules {
		request.said.DestinationICAO = pending.DestinationICAO
		request.said.AltitudeFt = pending.AltitudeFt
	}

	// The altitude is taken first so that an identifier this dataset cannot
	// place does not lose the level said with it.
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

	// The filed plan fills in whatever the pilot has not said.
	if why := planIsNotThisDeparture(filed, input.Station.Facility); why != "" {
		// A plan belongs to a departure from a particular field. This one is for
		// another field, so it could clear the aircraft to the wrong destination.
		request.routeNone = why
		return request, "", ""
	}
	if request.destinationICAO == "" && filed.Destination != "" {
		if airport, _, problem := m.resolve(ctx, filed.Destination); problem == "" {
			// A destination this dataset does not have is left out, and the pilot
			// is asked instead.
			request.destinationICAO = airport.ICAO
			request.destinationFrom = SourceFiled
		}
	}
	if request.altitudeFt == 0 && filed.CruiseAltitudeFt > 0 {
		// The filed cruise is still an altitude the pilot asked for.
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

// detail is the pilot answering a question this controller asked. With no open
// request there is nothing to attach the answer to, so the pilot is asked to
// say again.
func (m *Module) detail(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan, input contract.Input, judged judgement) (contract.Outcome, error) {
	pending := state.openRequest(input.Since())
	if pending == nil {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	return m.clear(ctx, rec, state, filed, input, judged, pending.Rules)
}

// categoryFor is what kind of transmission each departure is. An IFR clearance
// is a clearance. A VFR departure is an instruction: it gives a code and a
// channel, and does not authorize takeoff.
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
		// After the void time the pilot is asking for a new release, not for the
		// expired words again.
		return false
	}
	if asked := normalizeICAO(judged.Slot("destination_icao")); asked != "" && asked != existing.DestinationICAO {
		return false
	}
	if rules == RulesVFR {
		// A VFR pilot who now wants a different kind of departure is making a new
		// request, even though the rules and code stay the same.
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

// filed is what this flight filed, and whether a plan was read. A flight with
// no plan is ordinary and is worked by asking. The caller has to tell a failed
// lookup from a plan that changed, so a missing plan is reported rather than
// returned as an empty one.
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
// Anything that is not a whole hundred feet between altitudeFloorFt and
// altitudeCeilingFt is treated as a transcription error, and Delivery asks
// again.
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

// pressure is the altimeter setting for this field, or nil. It comes from the
// simulator's own weather, which is what the pilot is flying in. A stale
// observation is worse than none, so it is left out.
func (m *Module) pressure(ctx context.Context, input contract.Input) contract.Words {
	observation, fresh := contract.FreshObservation(ctx, m.weather, input, staleObservation)
	if !fresh {
		return nil
	}
	return spokenPressure(observation)
}

// saysGroundBack reports a transmission naming the channel this position sent
// the aircraft to. Other channels do not count, because a clearance readback
// names the departure frequency too. State recorded without a Ground channel
// accepts any channel except this position's own and the clearance's departure
// one.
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
// here: "Ground", or "Tower" where the tower works it because the field
// publishes no Ground of its own (FAA JO 7210.3 combined positions).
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
