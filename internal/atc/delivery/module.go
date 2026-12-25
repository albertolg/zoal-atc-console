package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is the version of Delivery's private state. Version 1 belongs to
// records written before Delivery issued clearances, which must not decode as
// this state.
const stateSchema uint16 = 2

// Delivery's own operating limits. They are controller judgements, so they are
// constants rather than configuration.
const (
	// readbackWindow is how long a pilot has to read a clearance back. It
	// allows for the pilot writing it down first.
	readbackWindow = 30 * time.Second
	// maxReadbackReminders bounds the reminders. A clearance nobody read back
	// still stands.
	maxReadbackReminders = 2
	// requestWindow is how long a clearance request stays open while Delivery
	// asks for the parts the pilot has not given. It allows time to look
	// something up, and is bounded so that an old answer is not used for a new
	// question.
	requestWindow = 5 * time.Minute
	// sessionWindow is how long this controller remembers an aircraft after the
	// last thing it decided about it. It is longer than any gap within one
	// departure and shorter than the usual gap between two flights from one
	// simulator.
	sessionWindow = 4 * time.Hour
	// maxReadbackAsks bounds how often Delivery asks for the part of a
	// clearance left out of an otherwise correct readback. Past it, the
	// readback is recorded as incomplete rather than accepted. Without a bound,
	// a model that never fills a slot would have it ask forever.
	maxReadbackAsks = 2
	// maxSquawkPrompts bounds how often Delivery asks about a transponder that
	// is not showing the assigned code.
	maxSquawkPrompts = 1
	// staleObservation is how old a weather report may be and still be used.
	// Stations report hourly, so this is one cycle plus slack. Past it,
	// Delivery gives no altimeter setting.
	staleObservation = 90 * time.Minute
	// altitudeFloorFt and altitudeCeilingFt bound a requested cruise altitude.
	// Anything outside them is taken as a transcription error.
	altitudeFloorFt   = 1000
	altitudeCeilingFt = 60000
)

// timerReadbackOverdue is the deadline for reading a clearance back.
const timerReadbackOverdue = "delivery.readback_overdue"

// coordinationHandoff tells Ground that an aircraft Delivery cleared is about
// to call.
const coordinationHandoff = "delivery.handoff"

// coordinationCallForGround passes a call to Ground where the two positions
// share a channel. To the pilot they are one controller, so a request to taxi
// is answered rather than redirected to the frequency it was made on.
const coordinationCallForGround = "delivery.call_for_ground"

// groundCall is the transmission Ground answers: the words as Delivery heard
// them, on the aircraft's own count of transmissions.
type groundCall struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence,omitempty"`
	TurnID     string  `json:"turnId,omitempty"`
	Ordinal    uint64  `json:"ordinal,omitempty"`
}

// handoff is the payload Ground receives with it.
type handoff struct {
	Callsign        string `json:"callsign,omitempty"`
	DestinationICAO string `json:"destinationIcao,omitempty"`
	SquawkCode      string `json:"squawkCode,omitempty"`
}

// Dependencies are the ports Delivery holds. All are optional at construction,
// so that metadata and conformance tooling can build the module without
// infrastructure. A turn that needs a missing port gets a safe outcome.
type Dependencies struct {
	// VariedPhrasing says the sentences that carry no instruction one of
	// the ways phrasebook.txt allows, chosen by the transmission. Off, every
	// sentence is said exactly as phraseology.go writes it.
	VariedPhrasing bool
	// Exchanges is the recent conversation this flight has had with the
	// console, across every position. It is read only to explain "unable".
	Exchanges contract.Exchanges
	// Model judges what a pilot meant. It never authorizes anything.
	Model contract.LanguageModel
	// Airports looks up the field and the destination. Without it Delivery can
	// talk to a pilot but cannot issue a clearance.
	Airports contract.Airports
	// Stations is the published position directory, which departure and Ground
	// frequencies are read from.
	Stations contract.Stations

	// Sectors is which of this field's positions for a role works an aircraft
	// where it is, at a field that publishes several. Optional.
	Sectors contract.Sectors
	// Weather is the field's own observation, for the altimeter setting. A
	// clearance can be issued without it.
	Weather contract.Weather
	// Plans is what the pilot filed. Without it Delivery has to ask for the
	// destination.
	Plans contract.FlightPlans
	// Field is the runway configuration in use, which decides the runway a
	// departure procedure has to serve. Ground and Tower read the same answer.
	Field contract.Configuration
	// Strips is the shared departure record, which later positions read the
	// clearance from. Without it Delivery still clears aircraft, but no other
	// position learns what it decided.
	Strips contract.Strips
	// Codes is the shared pool of transponder codes. Without it a code is
	// derived from the flight, and two aircraft can be given the same one.
	Codes contract.BeaconCodes
	// Airspace is the published boundary, read for how high this facility may
	// clear an aircraft: it can only assign airspace it holds.
	Airspace contract.Airspace
	// Information is the ATIS the field is broadcasting, which the letter a
	// pilot reports is checked against.
	Information contract.ATIS
	// Telephony is each operator's published radio name (FAA JO 7340.2).
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Fixes places the fixes that departure procedures and filed routes name,
	// so that a route naming no procedure can be given the one that reaches it
	// soonest. Optional: without it such a route gets none.
	Fixes contract.Fixes
}

// Module is the Clearance Delivery controller. The model judges language; this
// module decides every resulting ATC effect.
type Module struct {
	varied    bool
	exchanges contract.Exchanges
	telephony contract.Telephony
	model     contract.LanguageModel
	airports  contract.Airports
	stations  contract.Stations
	sectors   contract.Sectors
	weather   contract.Weather
	plans     contract.FlightPlans

	configuration contract.Configuration
	strips        contract.Strips
	codes         contract.BeaconCodes
	airspace      contract.Airspace
	information   contract.ATIS
	fixes         contract.Fixes
}

func New(deps Dependencies) *Module {
	return &Module{varied: deps.VariedPhrasing, exchanges: deps.Exchanges,
		telephony: deps.Telephony,
		model:     deps.Model, airports: deps.Airports,
		stations: deps.Stations, sectors: deps.Sectors, weather: deps.Weather, plans: deps.Plans,
		configuration: deps.Field, strips: deps.Strips, codes: deps.Codes,
		airspace: deps.Airspace, information: deps.Information, fixes: deps.Fixes,
	}
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleDelivery,
		Name:        "Clearance Delivery",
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
	return answeredInKind(turn.Input, contract.OnTheRadio(m.telephony, turn.Input, m.phrased(turn.Input, outcome))), nil
}

func (m *Module) handle(ctx context.Context, turn contract.Turn) (contract.Outcome, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Outcome{}, err
	}

	// Read once for the whole turn, and only for a pilot's transmission. World
	// changes arrive every few seconds for every aircraft, and few of them need
	// the plan.
	var filed contract.FlightPlan
	hasPlan := false
	if turn.Input.Kind == contract.InputPilotTranscript {
		filed, hasPlan = m.filed(ctx, turn.Input)
	}

	// Drop remembered state that belongs to an earlier flight. This applies to
	// every kind of input: a readback timer from the previous flight names the
	// same aggregate as the current clearance.
	held := state.Clearance
	state, ended := retire(state, turn.Input, filed, hasPlan)

	outcome, err := m.dispatch(ctx, state, filed, turn)
	if err != nil {
		return contract.Outcome{}, err
	}
	if ended == "" {
		if err := m.board(ctx, state, turn.Input, nil, &outcome); err != nil {
			return contract.Outcome{}, err
		}
		return outcome, nil
	}
	// First in the list, so the reducer clears the old flight before this
	// turn's own events land on top of it.
	retirement, err := contract.Event(eventSessionEnded, flightSessionEnded{
		Reason: ended, Callsign: turn.Input.Flight.Callsign,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome.Events = append([]contract.DomainEvent{retirement}, outcome.Events...)
	// The old flight's clearance leaves the board as a cancelled one does.
	if err := m.board(ctx, state, turn.Input, held, &outcome); err != nil {
		return contract.Outcome{}, err
	}
	return outcome, nil
}

func (m *Module) dispatch(ctx context.Context, state State, filed contract.FlightPlan, turn contract.Turn) (contract.Outcome, error) {
	switch turn.Input.Kind {
	case contract.InputPilotTranscript:
		return m.handlePilot(ctx, state, filed, turn.StateVersion, turn.Input)
	case contract.InputWorldChanged:
		return m.observe(ctx, state, filed, turn.Input)
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input, filed)
	case contract.InputCoordination:
		return m.handleCoordination(state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("delivery: unsupported input kind %q", turn.Input.Kind)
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

// field is the airport this station works, or the reason it could not be looked
// up, which the caller records as an event.
func (m *Module) field(ctx context.Context, input contract.Input) (contract.Airport, string) {
	return contract.AirportOf(ctx, m.airports, input.Station)
}

// recorder collects one turn's events and coordination, so that a policy branch
// can record a decision where it is made without handling an encoding error
// there.
type recorder struct{ contract.Recorder }

// awaiting records what this transmission changed, so that the change can be
// undone if the aircraft never received it. It is recorded here because a
// delivery result carries only the transmission's ID.
func (r *recorder) awaiting(input contract.Input, kind pendingKind, previous *Clearance) {
	r.Add(eventTransmissionPending, transmissionPending{
		ID: input.TransmissionID(), Kind: kind, At: input.Since(), Previous: previous,
	})
}

// coordinate tells another controller something Delivery has done. It is never
// a request.
func (r *recorder) coordinate(kind string, to contract.Role, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleDelivery, To: to}, payload)
}

// speak finishes the turn with something said on the radio. The words are kept
// in English, which is the transmission's Text and what every check reads, and
// in the pilot's language where Delivery speaks it.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.Transmit(sayWords(input, category, words), timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.Transmit(contract.Instructing(sayWords(input, category, words), elements...), timers...)
}

// sayWords is say with words from the role's messages.
func sayWords(input contract.Input, category contract.TransmissionCategory, words contract.Words) *contract.Transmission {
	return contract.SayIn(contract.RoleDelivery, spokenFor(input), category, words, requiresReadback(category))
}

// noField records why Delivery cannot look up the airport, and has the pilot
// stand by.
func (r *recorder) noField(input contract.Input, reason string) (contract.Outcome, error) {
	r.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: reason})
	return r.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
}
