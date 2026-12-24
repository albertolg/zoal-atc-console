package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 rather than 1 because a Clearance Delivery that decided
// nothing shipped first, and its private state was also version 1. A stored
// stub record must not decode as a controller that believes it has cleared
// somebody.
const stateSchema uint16 = 2

// Delivery's own operating limits. Each is a controller judgement about a
// clearance and a transponder, so they are constants here rather than
// configuration somebody could tune from outside the role.
const (
	// readbackWindow is how long a pilot has to read a clearance back. Longer
	// than a taxi instruction's window on purpose: a pilot copying a clearance
	// is writing it down before they say anything.
	readbackWindow = 30 * time.Second
	// Reminders are bounded. A clearance nobody read back still stands, and a
	// controller asking about it forever is talking over the frequency.
	maxReadbackReminders = 2
	// requestWindow is how long a clearance request stays open while Delivery
	// asks for the parts of it the pilot has not said yet. Generous, because
	// the pilot may be looking something up; bounded, because a destination
	// somebody gave before they went for coffee is not an answer to a question
	// asked now.
	requestWindow = 5 * time.Minute
	// sessionWindow is how long this controller's memory of an aircraft outlives
	// the last thing it decided about it.
	//
	// Longer than any gap inside one departure: a clearance is copied minutes
	// before push, and a pilot delayed past this has to talk to Delivery again
	// anyway, which starts the clock over. Shorter than the gap between two
	// journeys from one simulator, which is the case this exists for.
	sessionWindow = 4 * time.Hour
	// maxReadbackAsks bounds how often Delivery asks a pilot for the part of a
	// clearance they left out of an otherwise correct readback. Twice. A model
	// that never fills a slot would otherwise ask forever, and past the bound
	// the readback is recorded incomplete rather than accepted.
	maxReadbackAsks = 2
	// maxSquawkPrompts bounds how often Delivery asks about a transponder that
	// is not showing the assigned code. Once. A wrong code is worth saying, and
	// it is never worth saying repeatedly.
	maxSquawkPrompts = 1
	// staleObservation is how old a report may be and still be read onto a
	// radio. Stations report hourly, so this is one full cycle plus slack;
	// beyond it Delivery gives no altimeter rather than an old one.
	staleObservation = 90 * time.Minute
	// altitudeFloorFt and altitudeCeilingFt bound what this controller will
	// accept as a requested cruise altitude. Anything outside them is a
	// transcription, not a request.
	altitudeFloorFt   = 1000
	altitudeCeilingFt = 60000
)

// Timer kinds Delivery schedules for itself. The runtime carries them; what
// they mean and what happens when they fire is entirely local.
const timerReadbackOverdue = "delivery.readback_overdue"

// coordinationHandoff is Delivery telling Ground that an aircraft it cleared is
// about to call them. Delivery asks nothing of anybody: it owns every element
// of a clearance it issues, so this is the only thing it ever sends.
const coordinationHandoff = "delivery.handoff"

// coordinationCallForGround is a call Ground's half of a combined position
// answers. Where a field publishes no Delivery, Delivery works on Ground's own
// channel: one person, and a pilot asking that person to taxi is answered
// rather than told "unable, request taxi on this frequency". At TBPB, Adams
// Ground on 121.9, AA1123 asked to taxi three times and was refused each time.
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

// Dependencies are the ports Delivery holds. All are optional at construction
// so metadata and conformance tooling can build the module with no
// infrastructure at all; a live turn that needs a missing port gets a safe
// outcome rather than an invented one.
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
	// Airports is what a field and a destination actually are. Without it
	// Delivery can talk to a pilot but cannot clear them anywhere.
	Airports contract.Airports
	// Stations is the published position directory, so a departure frequency
	// and a Ground channel are read off the charts rather than invented.
	Stations contract.Stations

	// Sectors is which of this field's positions for a role works an aircraft
	// where it is, at a field that publishes several. It is optional: without
	// it this position names the channel it always named.
	Sectors contract.Sectors
	// Weather is the field's own observation, for the altimeter setting. A
	// clearance is still a clearance without one.
	Weather contract.Weather
	// Plans is what the pilot filed. A controller reads a clearance limit off
	// the strip rather than asking where somebody is going; without this the
	// only way to find out is to ask, which is what Delivery did.
	Plans contract.FlightPlans
	// Field is how the airport is being run, which is what decides the runway a
	// departure procedure has to serve. Ground and Tower read the same answer,
	// so an aircraft is not cleared out on a procedure for a runway nobody is
	// going to taxi it to.
	Field contract.Configuration
	// Strips is the public departure record. It is the only thing Delivery
	// writes that is not a transmission or a message to one named role: what an
	// aircraft is cleared to do is a fact every position after this one works
	// from, and it was private. Without it Delivery still clears aircraft, and
	// nobody downstream learns what it decided.
	Strips contract.Strips
	// Codes is the transponder-code pool. Whether a code is free is a question
	// about every other aircraft, so it cannot be answered from one flight's
	// private state. Without it this controller derives a code from the flight
	// and two aircraft can hold the same one, which is what it did before.
	Codes contract.BeaconCodes
	// Airspace is the published boundary, and Delivery reads it for one thing:
	// how high this facility may clear an aircraft off its own runway. A
	// clearance is authority to climb and a facility may only give away sky it
	// holds.
	Airspace contract.Airspace
	// Information is the ATIS the field is broadcasting. Delivery asks a pilot
	// to have it and checks the letter they report; it never claims a field has
	// none unless the field publishes none.
	Information contract.ATIS
	// Telephony is each operator's published radio name, FAA JO 7340.2's, so a
	// callsign is said the way it is said rather than the way it is written.
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Fixes places the fixes a departure procedure and a filed route name, so
	// a departure can be assigned to a route that names none of them: the one
	// whose path reaches the route soonest. Optional: without it a route that
	// names no procedure gets none.
	Fixes contract.Fixes
}

// Module is one Clearance Delivery implementation. The model judges language;
// this module remains the sole authority for every resulting ATC effect.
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

	// What the pilot filed, read once for the whole turn, and only when
	// somebody is talking. A world change arrives every couple of seconds for
	// every aircraft on the field, and asking a flight-plan service about each
	// one would be a lookup per aircraft per two seconds to answer a question
	// nobody asked. The other two session fences are free and run on everything.
	var filed contract.FlightPlan
	hasPlan := false
	if turn.Input.Kind == contract.InputPilotTranscript {
		filed, hasPlan = m.filed(ctx, turn.Input)
	}

	// Before anything is decided, decide whether what is remembered is even
	// about this flight. An input from a retired session must not be able to
	// mutate its successor, so this fences every kind of input and not only the
	// ones a pilot causes: yesterday's readback timer names the same aggregate
	// as today's clearance.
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
	// The clearance belonged to a flight that is over. It leaves the board the
	// same way a cancelled one does: whoever is in front of this controller
	// now, it is not the aircraft that was issued it.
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

// field is the airport this station works.
//
// The second return is why there is none, which becomes a Delivery event rather
// than a log line: a controller that cannot look up its own field has to leave
// a record of it, because everything it declines to do afterwards follows.
func (m *Module) field(ctx context.Context, input contract.Input) (contract.Airport, string) {
	return contract.AirportOf(ctx, m.airports, input.Station)
}

// say builds a Delivery transmission. Readback is decided by category through
// Delivery's own table, so nothing can transmit a clearance nobody has to
// repeat back.

// recorder accumulates one turn's events and coordination so a policy branch
// can record a decision where it is made, instead of threading encoding errors
// back through every return.
type recorder struct{ contract.Recorder }

// awaiting records that this transmission changed something, so the change can
// be undone if the radio reports that the aircraft never received it.
//
// Every caller is a place that already decided to change state. Recording it
// here rather than at the delivery result is what makes the undo specific: the
// result carries a transmission ID and nothing about what it meant.
func (r *recorder) awaiting(input contract.Input, kind pendingKind, previous *Clearance) {
	r.Add(eventTransmissionPending, transmissionPending{
		ID: input.TransmissionID(), Kind: kind, At: input.Since(), Previous: previous,
	})
}

// coordinate tells another controller something Delivery has done. Nothing here
// is a request: Delivery owns everything it says.
func (r *recorder) coordinate(kind string, to contract.Role, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleDelivery, To: to}, payload)
}

// speak finishes the turn with something said on the radio.
//
// The words are said twice: in English, which is the transmission's Text and
// what every check reads, and in the pilot's language where Delivery speaks
// it, which is what they hear.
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

// noField records why Delivery cannot look up the airport and stands the pilot
// by. A clearance to a field the console cannot describe is a clearance to
// somewhere nobody checked.
func (r *recorder) noField(input contract.Input, reason string) (contract.Outcome, error) {
	r.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: reason})
	return r.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
}
