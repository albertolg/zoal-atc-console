package departure

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 rather than 1 because a Departure that decided nothing
// shipped first, and its private state was also version 1.
const stateSchema uint16 = 2

// Departure's own operating limits. Every one of them is a judgement about a
// radar picture, so they are constants in this package rather than
// configuration somebody could tune from outside the role.
const (
	// readbackWindow is how long a pilot has to read back a climb before
	// Departure asks again.
	readbackWindow = 20 * time.Second
	// Reminders are bounded. An unread-back climb leaves the aircraft at the
	// altitude it already had, which is where it is safe.
	maxReadbackReminders = 2

	// identifiedNM is how far from the field an aircraft may be and still be
	// identified by having just departed it. FAA JO 7110.65 5-3-1 identifies a
	// departure by watching its target leave the runway, and this console has
	// watched it continuously since the gate; beyond this distance that story
	// is no longer what is happening, and the aircraft is asked where it is.
	identifiedNM = 30
	// staleObservation is how old a weather report may be and still be read
	// out: an altimeter setting from before that is one nobody is flying on.
	staleObservation = 90 * time.Minute
	// maxTrafficCalls bounds how often one aircraft is told about traffic
	// before Departure stops filling the frequency.
	maxTrafficCalls = 3
	// trafficSpacing is how long an advisory waits after this position last
	// spoke to the aircraft. One activation is one transmission, and the
	// position reports that queue behind a slow judgement each become one: out
	// of CYUL the check-in answer went out with four traffic calls behind it in
	// sixteen milliseconds. An advisory is the one transmission here that can
	// wait (FAA JO 7110.65 2-1-1: first priority to separation, then safety
	// alerts, then everything else), and twenty seconds is an instruction and
	// its readback.
	trafficSpacing = 20 * time.Second

	// altitudeFloorFt and altitudeCeilingFt bound what this controller will
	// accept as a requested altitude. Anything outside them is a transcription,
	// not a request.
	altitudeFloorFt   = 1000
	altitudeCeilingFt = 60000
	// levelStepFt is the granularity a level is assigned at, and the step the
	// walk up this position's airspace takes. Altitudes are assigned in whole
	// thousands, so a ceiling found any finer than this could not be said.
	levelStepFt = 1000
	// aboveAssignedFt is how far above its assigned level an aircraft has to be
	// before this position says anything about it.
	//
	// Seven hundred, which is Oceanic's verifyToleranceFt for the same reason
	// and worth stating again here: this console sees an altitude and never a
	// vertical rate, so one sample above the assignment could be a level-off
	// overshoot rather than a level nobody is holding. Seven hundred is past
	// where an overshoot settles, and well short of the four thousand a live
	// flight was actually at.
	//
	// It is asked in one direction only. An aircraft below its assigned level is
	// climbing to it, which is what a departure does for most of the time this
	// position works it; an aircraft above it has gone past what it was cleared
	// to.
	aboveAssignedFt = 700
	// maxCeilingProbes bounds that walk. Thirty thousand feet of it is more
	// than any terminal area is tall, and the walk stops at the level the
	// aircraft is already cleared to long before this in every real case.
	maxCeilingProbes = 30
)

// Timer kinds Departure schedules for itself.
const timerReadbackOverdue = "departure.readback_overdue"

// Coordination kinds Departure speaks. The first is Tower's, and its name and
// payload shape belong to the exchange rather than to either package.
const (
	coordinationTowerHandoff = "tower.handoff"
	coordinationHandoff      = "departure.handoff"
)

// handoff is the payload that travels with an aircraft.
type handoff struct {
	Callsign string `json:"callsign,omitempty"`
	Runway   string `json:"runway,omitempty"`
	// AltitudeFt is what the aircraft was last cleared to by this controller,
	// so whoever takes it knows what it is doing rather than only where it is.
	AltitudeFt int `json:"altitudeFt,omitempty"`
	// Emergency is "distress" or "urgency" for an aircraft in one, and
	// Problem what the pilot said is wrong, so the position taking it gives it
	// priority without asking again.
	Emergency string `json:"emergency,omitempty"`
	Problem   string `json:"problem,omitempty"`
	// EmergencyAirport is where it is going to land, once known.
	EmergencyAirport string `json:"emergencyAirport,omitempty"`
	// HeadingDeg is the magnetic heading the aircraft is on, where it is
	// handed over on a vector, and Toward the fix the vector was for: the
	// position taking it owns getting it back to its route (C54).
	HeadingDeg int    `json:"headingDeg,omitempty"`
	Toward     string `json:"toward,omitempty"`
	// SameChannel is a handoff to the position this one shares a channel and
	// a controller with: the receiver has the aircraft identified already.
	SameChannel bool `json:"sameChannel,omitempty"`
}

// Dependencies are the ports Departure holds. All are optional at construction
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
	// Stations are the positions the field publishes, so an aircraft in an
	// emergency wanting to land is handed to the one that can land it.
	Stations contract.Stations
	// Airports is the field this position departs aircraft from: where it is,
	// so a target near it can be identified and a position can be described.
	Airports contract.Airports
	// Airspace is the published boundary. Departure reads it to know when an
	// aircraft has climbed out of the terminal area, and to know that a climb
	// it was asked for is not its to give.
	Airspace contract.Airspace
	// Strips is the public departure record: what the position that cleared
	// this aircraft actually issued. Without it this controller identifies by
	// geometry alone and takes the pilot's word for the level somebody else
	// cleared them to.
	Strips contract.Strips
	// Fixes turns the first name on the cleared route into a place, which is
	// what a vector on a radar-vectored SID is aimed at. Without it this
	// position can still vector, but only toward the destination airport.
	Fixes contract.Fixes
	// Telephony is each operator's published radio name, FAA JO 7340.2's, so a
	// callsign is said the way it is said rather than the way it is written.
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Levels is every aircraft's assigned level, shared between positions, so
	// a level is given only where it keeps this aircraft separated from the
	// ones other controllers are working (FAA JO 7110.65 5-5-4, 4-5-1).
	Levels contract.Levels
	// Sizes is each type's published engine class, which decides the slowest
	// speed a departure may be assigned (FAA JO 7110.65 5-7-3). Without it no
	// speed is assigned and an overtaking aircraft is turned instead.
	Sizes contract.AircraftSizes
	// Plans is what the pilot filed, read for the points the route passes
	// through, so a vector ends toward the next one rather than one already
	// behind the aircraft. Without it a vector ends toward the fix it was
	// turned for.
	Plans contract.FlightPlans
	// Terminal is whether a point is inside this airport's own terminal
	// airspace, which is what decides that an aircraft is still this
	// position's. Without it, a volume is this position's when it is filed
	// under this airport.
	// Jurisdictions is every position whose airspace contains a point. Where
	// the published volumes overlap, the sky is still this position's while
	// any of them is its own, and it hands the aircraft on only once none is
	// (FAA JO 7110.65 2-1-14, 5-4-5). Optional: without it the smallest
	// volume decides.
	Jurisdictions contract.Jurisdictions
	Terminal      contract.TerminalAreas
	// Nearby is the fields around a point, and Surfaces and Wake whether one
	// can take an aircraft, so an emergency can be offered the nearest and a
	// field it calls by name can be found. Optional.
	Nearby   contract.NearbyAirports
	Surfaces contract.Surfaces
	Wake     contract.WakeCategories
	// Terrain is the lowest altitude the ground allows along a path, asked
	// before a heading, a direct or a level on one is given (terrain.go), and
	// the ground under the aircraft itself (terrain_alert.go). Optional:
	// without it the ground is not considered.
	Terrain contract.Terrain
	// Weather is the field's altimeter setting, which an alert for the ground
	// carries everywhere but under the FAA. Optional: without it the alert is
	// said without one.
	Weather contract.Weather
}

// Module is one Departure implementation. The model judges language; this
// module remains the sole authority for every resulting ATC effect.
type Module struct {
	varied    bool
	exchanges contract.Exchanges
	levels    contract.Levels
	telephony contract.Telephony
	model     contract.LanguageModel
	airports  contract.Airports
	airspace  contract.Airspace
	strips    contract.Strips
	fixes     contract.Fixes
	sizes     contract.AircraftSizes
	stations  contract.Stations
	plans     contract.FlightPlans
	terminal  contract.TerminalAreas
	covering  contract.Jurisdictions
	nearby    contract.NearbyAirports
	surfaces  contract.Surfaces
	wake      contract.WakeCategories
	terrain   contract.Terrain
	weather   contract.Weather
}

func New(deps Dependencies) *Module {
	return &Module{varied: deps.VariedPhrasing, exchanges: deps.Exchanges,
		levels:    deps.Levels,
		telephony: deps.Telephony,
		model:     deps.Model, airports: deps.Airports,
		airspace: deps.Airspace, strips: deps.Strips, fixes: deps.Fixes,
		sizes: deps.Sizes, stations: deps.Stations, plans: deps.Plans,
		terminal: deps.Terminal, covering: deps.Jurisdictions,
		nearby: deps.Nearby, surfaces: deps.Surfaces, wake: deps.Wake,
		terrain: deps.Terrain, weather: deps.Weather,
	}
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleDeparture,
		Name:        "Departure",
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
// A record about another airport is not this one's. Departure's record of a
// flight out of Ottawa (its climb, its vector, the runway it left) would
// otherwise meet the same aircraft leaving Toronto on the next leg. A flight
// keeps one ID for its whole journey, so the record now says which field it is
// about, and an aircraft on this position's frequency at another field starts
// from nothing. Only on the frequency: position reports are filed under
// whichever airport is nearest, and passing one is not working it.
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
			return rec.Silent("departure_flight_session_ended")
		}
		return m.observe(ctx, state, turn.Input)
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputCoordination:
		switch event := turn.Input.Coordination; {
		case event != nil && event.Kind == contract.CoordinationHandoffOffer:
			return m.answerOffer(ctx, state, turn.Input)
		case event != nil && event.IsHandoffAnswer():
			return m.handleOfferAnswer(state, turn.Input)
		case event != nil && event.Kind == coordinationReleaseRequest:
			return m.release(turn.Input)
		}
		return m.handleCoordination(state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("departure: unsupported input kind %q", turn.Input.Kind)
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

// say builds a Departure transmission.
func say(input contract.Input, category contract.TransmissionCategory, words contract.Words) *contract.Transmission {
	return contract.SayIn(contract.RoleDeparture, spokenFor(input), category, words, requiresReadback(category))
}

// recorder accumulates one turn's events and coordination so a policy branch
// can record a decision where it is made.
type recorder struct{ contract.Recorder }

// coordinate addresses a handoff to the next role, naming the position the
// pilot was told to contact so a call on its frequency reaches that one.
func (r *recorder) coordinate(kind string, to contract.Role, station string, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleDeparture, To: to, StationID: station}, payload)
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

// field is the airport this position departs aircraft from.
func (m *Module) field(ctx context.Context, input contract.Input) (contract.Airport, string) {
	return contract.AirportOf(ctx, m.airports, input.Station)
}
