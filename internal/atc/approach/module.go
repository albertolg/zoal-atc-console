package approach

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 rather than 1 because an Approach that decided nothing
// shipped first, and its private state was also version 1.
const stateSchema uint16 = 2

// Approach's own operating limits. Every one of them is a judgement about a
// radar picture or a weather report, so they are constants in this package.
const (
	readbackWindow       = 20 * time.Second
	maxReadbackReminders = 2

	// reportedToleranceNM is how far a pilot's own position report may be from
	// where the console sees them and still be the same aircraft. Wide enough
	// for a rounded estimate, tight enough that a report which does not match
	// the target is not accepted as identification of it.
	reportedToleranceNM = 6
	// towerHandoffNM is where an arrival stops being this position's and starts
	// being the runway's. Ten miles is far enough out that Tower has time to
	// sequence them and close enough that the approach is established.
	towerHandoffNM = 10

	// trafficNM, trafficFt and maxTrafficCalls bound what is worth calling, the
	// same way a departure controller bounds it.
	trafficNM       = 5
	trafficFt       = 1500
	maxTrafficCalls = 3

	// visualCeilingFt and visualVisibilityMeters are the weather a field needs
	// for a visual approach: FAA JO 7110.65 7-4-3 requires the controller to
	// ensure conditions there are VFR, and these are what VFR means at an
	// airport — a thousand foot ceiling and three miles.
	visualCeilingFt        = 1000
	visualVisibilityMeters = 4828
	// staleObservation is how old a report may be and still be the weather this
	// controller says a field has.
	staleObservation = 90 * time.Minute
)

const timerReadbackOverdue = "approach.readback_overdue"

// coordinationHandoff is Approach passing an arrival to Tower. What arrives
// from Departure and the centre is recorded rather than answered.
const coordinationHandoff = "approach.handoff"

// handoff is the payload that travels with an aircraft.
type handoff struct {
	Callsign   string `json:"callsign,omitempty"`
	Runway     string `json:"runway,omitempty"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	// Approach names what the aircraft was cleared for, so the position taking
	// it knows what it is doing rather than only where it is.
	Approach string `json:"approach,omitempty"`
	// Emergency is "distress" or "urgency" for an aircraft that declared one,
	// with what is wrong where the pilot said: the tower is told before the
	// pilot calls, rather than finding out from them (A53).
	Emergency string `json:"emergency,omitempty"`
	Problem   string `json:"problem,omitempty"`
}

// handedEmergency is the emergency as the handoff names it.
func handedEmergency(emergency *Emergency) string {
	switch {
	case emergency == nil:
		return ""
	case emergency.Distress:
		return "distress"
	default:
		return "urgency"
	}
}

func emergencyProblem(emergency *Emergency) string {
	if emergency == nil {
		return ""
	}
	return emergency.Problem
}

// Dependencies are the ports Approach holds. All are optional at construction
// so metadata and conformance tooling can build the module with no
// infrastructure at all.
type Dependencies struct {
	// VariedPhrasing says the sentences that carry no instruction one of
	// the ways phrasebook.txt allows, chosen by the transmission. Off, every
	// sentence is said exactly as phraseology.go writes it.
	VariedPhrasing bool
	// Exchanges is the recent conversation this flight has had with the
	// console, across every position. It is read only to explain "unable":
	// which next step fits a request this position holds nothing for.
	Exchanges contract.Exchanges
	// Model judges what a pilot meant. It never authorizes anything.
	Model contract.LanguageModel
	// Plans is what the pilot filed, read for the arrival the route ends on,
	// and Fixes places that arrival's fixes: an aircraft flying an arrival
	// that joins its approach is cleared from it rather than vectored (A35).
	// Without them every arrival is vectored.
	Plans contract.FlightPlans
	Fixes contract.Fixes
	// Airports is the field an arrival is going to: where it is, and what it is
	// called.
	Airports contract.Airports
	// Airspace is the published boundary, which is how this position knows an
	// aircraft is one of its own.
	Airspace contract.Airspace
	// Stations is the published directory, for the channel an arrival is sent
	// to next.
	Stations contract.Stations

	// Sectors is which of this field's positions for a role works an aircraft
	// where it is, at a field that publishes several. It is optional: without
	// it this position names the channel it always named.
	Sectors contract.Sectors
	// Weather is the field's own report. A visual approach is a weather
	// decision before it is anything else.
	Weather contract.Weather
	// Field is the runway in use at this facility, which is the runway an
	// arrival is told to expect before it has been given one. Optional:
	// without it the runway is only what the pilot asked for.
	Field contract.Configuration
	// Surfaces is the airport diagram, which is where the runway is. It is
	// what a vector to final is measured from; without it an approach is
	// cleared without one, as it was before.
	Surfaces contract.Surfaces
	// Telephony is each operator's published radio name, FAA JO 7340.2's, so a
	// callsign is said the way it is said rather than the way it is written.
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Levels is every aircraft's assigned level, shared between positions, so
	// a level is given only where it keeps this aircraft separated from the
	// ones other controllers are working (FAA JO 7110.65 5-5-4, 4-5-1).
	Levels contract.Levels
	// Sizes is the published aircraft characteristics, for which aircraft are
	// turbojets: the speeds this position may assign depend on it (FAA JO
	// 7110.65 5-7-3). Optional: without it no speed is assigned.
	Sizes contract.AircraftSizes
	// Wake is each type's wake turbulence category, for the caution an
	// arrival following a heavy is given with its visual approach (FAA JO
	// 7110.65 2-1-20, A63). Optional: without it no caution is said.
	Wake contract.WakeCategories
	// Strips is the clearance an aircraft departed under, which says where it
	// is going: an aircraft cleared to somewhere else is passing through this
	// position's sky, not landing in it (A34). Optional: without it the filed
	// plan and the handoff decide.
	Strips contract.Strips
	// Jurisdictions is every position whose airspace contains a point, so an
	// aircraft passing through is handed on when it leaves this position's own
	// sky rather than when somebody else's smaller volume appears under it
	// (FAA JO 7110.65 2-1-14, 5-4-5). Optional: without it the smallest volume
	// decides.
	Jurisdictions contract.Jurisdictions
	// Nearby is the fields around an aircraft, so one landing at another is not
	// warned of the ground (A92). Optional.
	Nearby contract.NearbyAirports
	// Terrain is the ground under a heading or a level this position gives
	// (A91), and under an aircraft on its frequency (A92). Optional: without it, and wherever it has no answer, the published
	// sector altitudes are the only floor.
	Terrain contract.Terrain
}

// Module is one Approach implementation.
type Module struct {
	varied    bool
	exchanges contract.Exchanges
	levels    contract.Levels
	telephony contract.Telephony
	model     contract.LanguageModel
	airports  contract.Airports
	airspace  contract.Airspace
	stations  contract.Stations
	sectors   contract.Sectors
	weather   contract.Weather
	inUse     contract.Configuration
	surfaces  contract.Surfaces
	sizes     contract.AircraftSizes
	wake      contract.WakeCategories
	plans     contract.FlightPlans
	fixes     contract.Fixes
	strips    contract.Strips
	covering  contract.Jurisdictions
	terrain   contract.Terrain
	nearby    contract.NearbyAirports
}

func New(deps Dependencies) *Module {
	return &Module{varied: deps.VariedPhrasing, exchanges: deps.Exchanges,
		levels:    deps.Levels,
		telephony: deps.Telephony,
		model:     deps.Model, airports: deps.Airports, airspace: deps.Airspace,
		stations: deps.Stations, sectors: deps.Sectors, weather: deps.Weather,
		inUse: deps.Field, surfaces: deps.Surfaces, sizes: deps.Sizes, wake: deps.Wake,
		plans: deps.Plans, fixes: deps.Fixes, strips: deps.Strips, covering: deps.Jurisdictions,
		terrain: deps.Terrain, nearby: deps.Nearby,
	}
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleApproach,
		Name:        "Approach",
		StateSchema: stateSchema,
		Subscriptions: []contract.InputKind{
			contract.InputPilotTranscript,
			contract.InputWorldChanged,
			contract.InputTimerFired,
			contract.InputCoordination,
			contract.InputDeliveryResult,
		},
	}
}

func (*Module) InitialState() json.RawMessage { return encodeState(initialState()) }

// Handle decides, and then says the callsign the way it is said on the radio.
func (m *Module) Handle(ctx context.Context, turn contract.Turn) (contract.Outcome, error) {
	outcome, err := m.handle(ctx, turn)
	if err != nil {
		return outcome, err
	}
	m.recordLevels(ctx, turn.Input, outcome)
	return contract.OnTheRadio(m.telephony, turn.Input, m.phrased(turn.Input, outcome)), nil
}

func (m *Module) handle(ctx context.Context, turn contract.Turn) (contract.Outcome, error) {
	state, moved, err := currentRecord(turn)
	if err != nil {
		return contract.Outcome{}, err
	}
	turn.Input.World.Ownship = inWind(turn.Input.World.Ownship, state.Wind)
	outcome, err := m.dispatch(ctx, state, turn)
	if err != nil {
		return contract.Outcome{}, err
	}
	return outcome.Following(moved), nil
}

// currentRecord is what this position remembers about the aircraft, and the
// event that started it again where what it remembered was about another
// airport.
//
// A record about another airport is not this one's. Approach's record of one
// arrival (its runway, its clearance, the vectors it was on) would otherwise
// meet the same aircraft arriving somewhere else. A flight keeps one ID for its
// whole journey, so the record now says which field it is about, and an
// aircraft on this position's frequency at another field starts from nothing.
// Only on the frequency: position reports are filed under whichever airport is
// nearest, and passing one is not working it.
func currentRecord(turn contract.Turn) (State, []contract.DomainEvent, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return State{}, nil, err
	}
	moved, err := contract.MovedAirport(eventFacilityWorked, state.Facility, turn.Input, state.apply)
	return state, moved, err
}

func (m *Module) dispatch(ctx context.Context, state State, turn contract.Turn) (contract.Outcome, error) {
	switch turn.Input.Kind {
	case contract.InputPilotTranscript:
		return m.handlePilot(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputWorldChanged:
		if ended := turn.Input.WorldEvent; ended != nil && ended.Kind == contract.WorldSessionEnded {
			// The pilot pressed "new flight". A console knows a flight by its
			// plugin installation, so the next journey arrives under the same
			// flight ID, and everything this position remembers is about the
			// last one. Out of Ottawa, Departure answered a check-in with
			// "contact Toronto Center one two four point zero two five": the
			// handoff it had given the same aircraft leaving Toronto an hour
			// before.
			rec := &recorder{}
			rec.Add(eventFlightSessionEnded, flightSessionEnded{})
			return rec.Silent("approach_flight_session_ended")
		}
		outcome, err := m.observe(ctx, state, turn.Input)
		if err != nil {
			return outcome, err
		}
		if outcome, err = perishable(state, turn.Input, outcome); err != nil {
			return outcome, err
		}
		return m.announceRunwayChange(ctx, turn.Input, outcome), nil
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputCoordination:
		switch event := turn.Input.Coordination; {
		case event != nil && event.Kind == contract.CoordinationHandoffOffer:
			return m.answerOffer(ctx, turn.Input)
		case event != nil && event.IsHandoffAnswer():
			return m.handleOfferAnswer(ctx, state, turn.Input)
		case event != nil && event.Kind == contract.CoordinationInquiry:
			return m.answerInquiry(ctx, state, turn.Input)
		}
		return m.handleCoordination(state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("approach: unsupported input kind %q", turn.Input.Kind)
	}
}

func (*Module) Reduce(raw json.RawMessage, events []contract.DomainEvent) (json.RawMessage, error) {
	state, err := decodeState(raw)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if err := state.apply(event); err != nil {
			return nil, err
		}
	}
	return encodeState(state), nil
}

func say(input contract.Input, category contract.TransmissionCategory, words contract.Words) *contract.Transmission {
	return contract.SayIn(contract.RoleApproach, spokenFor(input), category, words, requiresReadback(category))
}

type recorder struct{ contract.Recorder }

// coordinate addresses a handoff to the next role, naming the position the
// pilot was told to contact so it reaches that one.
func (r *recorder) coordinate(kind string, to contract.Role, station string, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleApproach, To: to, StationID: station}, payload)
}

// The words are said twice: in English, which is the transmission's Text and
// what every check reads, and in the pilot's language where this position
// speaks it, which is what they hear.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.instruct(input, category, words, nil, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	transmission := contract.Instructing(say(input, category, words), elements...)
	transmission.RequiresReadback = transmission.RequiresReadback || alertReadBack(category, elements)
	return r.Transmit(transmission, contract.AllowForSaying(transmission.Said(), timers, timerReadbackOverdue)...)
}

// readbacks is this position's readback deadline: its own timer kind and its
// own window.
var readbacks = contract.ReadbackClock{Kind: timerReadbackOverdue, Window: readbackWindow}

// field is the airport this position works arrivals into.
func (m *Module) field(ctx context.Context, input contract.Input) (contract.Airport, string) {
	return contract.AirportOf(ctx, m.airports, input.Station)
}
