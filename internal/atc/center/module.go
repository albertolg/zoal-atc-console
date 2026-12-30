package center

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 because an earlier Center state with a different shape was
// stored as version 1.
const stateSchema uint16 = 2

// Center's own operating limits.
const (
	readbackWindow       = 20 * time.Second
	maxReadbackReminders = 2

	trafficNM       = 8
	trafficFt       = 2000
	maxTrafficCalls = 3

	altitudeFloorFt   = 1000
	altitudeCeilingFt = 60000
	// hemisphericFloorFt is where FAA JO 7110.65 4-5-2 starts applying: below
	// three thousand feet the direction of flight does not decide the altitude.
	hemisphericFloorFt = 3000
	// hemisphericCeilingFt is where its table stops alternating by a thousand
	// feet. Above it the rule is a different table, and this controller does
	// not apply one it has not implemented.
	hemisphericCeilingFt = 41000
	// magneticMarginDeg is how close to due north or south a true course may
	// be before this controller stops deciding direction from it, where it
	// has no variation to make the course magnetic. The rule is written on
	// magnetic course, and near the boundary true and magnetic can disagree
	// about which half of the compass an aircraft is in. With a variation the
	// course is magnetic and the rule is applied as written.
	magneticMarginDeg = 30
)

const timerReadbackOverdue = "center.readback_overdue"

// Dependencies are the ports Center holds. Every port described as optional may
// be nil.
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
	// Plans is what the pilot filed. It is read where there is no strip: a
	// centre works from the filed flight plan whether or not this console
	// still holds the clearance Delivery issued. Optional.
	Plans contract.FlightPlans
	// Airspace is the published boundary: it decides what this position may
	// assign and when an aircraft stops being its own.
	Airspace contract.Airspace
	// Jurisdictions is every position whose airspace contains a point. Where two
	// enroute areas overlap in the published files, the aircraft stays with
	// this position while one of them is its own: airspace is delegated to one
	// controller at a time, and an aircraft is handed off before it enters the
	// next one's (FAA JO 7110.65 2-1-14, 5-4-5). A terminal area under the
	// aircraft is still the terminal's, because that airspace is delegated out
	// of the centre's. Optional: without it the smallest volume decides.
	Jurisdictions contract.Jurisdictions
	// Strips is the public departure record. An enroute controller taking a
	// departure reads the level it was told to expect from it.
	Strips contract.Strips
	// Airports is where the destination's published procedures are read from:
	// which arrival this aircraft filed, and whether the field publishes it.
	Airports contract.Airports
	// Stations is the position directory. An arrival is handed to the terminal
	// facility published for its destination, not to the owner of a volume of
	// sky.
	Stations contract.Stations

	// Sectors is which of a field's positions for a role works an aircraft
	// where it is, at a field that publishes several. Optional: without it the
	// first position published for the role is used.
	Sectors contract.Sectors
	// Fixes is where the fixes on an arrival are. Optional: without it a
	// descent cannot be planned to a published restriction.
	Fixes contract.Fixes
	// Declination is the magnetic variation where the aircraft is, which
	// makes the course the direction-of-flight rule is decided on a magnetic
	// one. Optional: without it the rule is applied only well clear of north
	// and south.
	Declination contract.Declination
	// Field is the runway in use at the destination, which decides which of
	// an arrival's runway transitions the aircraft will fly and therefore
	// which restrictions it has to meet. Optional: without it every runway
	// transition is considered and the most demanding one plans the descent.
	Field contract.Configuration
	// Telephony is each operator's published radio name (FAA JO 7340.2).
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Levels is every aircraft's assigned level, shared between positions, so
	// a level is given only where it keeps this aircraft separated from the
	// ones other controllers are working (FAA JO 7110.65 5-5-4, 4-5-1). Without
	// it this position separates only from where aircraft are.
	Levels contract.Levels
	// Terrain is the lowest altitude over the ground along a path, for an
	// aircraft on a heading or a direct this position gave. Optional: without
	// it levels and directs are given without a terrain check.
	Terrain contract.Terrain
	// Weather is each field's reported observation, read to a pilot who asks
	// for their destination's weather. Optional: without it the question is
	// referred to the ATIS.
	Weather contract.Weather
	// Information is the terminal information each field publishes, which is
	// where a pilot is sent for the destination's weather when this position
	// has no observation to read. Optional.
	Information contract.ATIS
	// Settings say whether the open tier of answering runs for Center.
	// Optional: without it the tier is off.
	Settings contract.Settings
	// Surfaces and Terminal, with Wake and Sizes, let the open tier answer
	// questions about runways, terminal areas and aircraft types. Surfaces,
	// Wake and Sizes also say whether a field can take an aircraft in an
	// emergency. Optional.
	Surfaces contract.Surfaces
	Terminal contract.TerminalAreas
	Wake     contract.WakeCategories
	Sizes    contract.AircraftSizes
	// Nearby is the fields around a point, so an aircraft in an emergency can
	// be offered the nearest, and one it calls by name can be found. Optional.
	Nearby contract.NearbyAirports
}

// Module is one Center implementation.
type Module struct {
	varied    bool
	exchanges contract.Exchanges
	levels    contract.Levels
	telephony contract.Telephony
	model     contract.LanguageModel
	airspace  contract.Airspace
	covering  contract.Jurisdictions
	strips    contract.Strips
	plans     contract.FlightPlans
	airports  contract.Airports
	stations  contract.Stations
	sectors   contract.Sectors
	fixes     contract.Fixes
	field     contract.Configuration
	magnetic  contract.Declination
	weather   contract.Weather
	atis      contract.ATIS
	settings  contract.Settings
	surfaces  contract.Surfaces
	terminal  contract.TerminalAreas
	wake      contract.WakeCategories
	sizes     contract.AircraftSizes
	nearby    contract.NearbyAirports
	terrain   contract.Terrain
}

func New(deps Dependencies) *Module {
	m := &Module{
		varied: deps.VariedPhrasing, exchanges: deps.Exchanges,
		model: deps.Model, plans: deps.Plans, airspace: deps.Airspace, covering: deps.Jurisdictions,
		strips: deps.Strips, airports: deps.Airports, stations: deps.Stations, sectors: deps.Sectors,
		fixes: deps.Fixes, magnetic: deps.Declination, field: deps.Field, telephony: deps.Telephony,
		levels: deps.Levels, terrain: deps.Terrain,
	}
	// What a pilot's question or an emergency can reach beyond the aircraft's
	// own route.
	m.weather, m.atis, m.settings = deps.Weather, deps.Information, deps.Settings
	m.surfaces, m.terminal, m.nearby = deps.Surfaces, deps.Terminal, deps.Nearby
	m.wake, m.sizes = deps.Wake, deps.Sizes
	return m
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleCenter,
		Name:        "Center",
		StateSchema: stateSchema,
		Subscriptions: []contract.InputKind{
			contract.InputPilotTranscript,
			contract.InputWorldChanged,
			contract.InputTimerFired,
			contract.InputCoordination,
			contract.InputDeliveryResult,
			contract.InputAircraftReading,
		},
	}
}

func (*Module) InitialState() json.RawMessage { return encodeState(initialState()) }

// Handle decides, records the levels it assigned where every other position can
// see them, and says the callsign the way it is said on the radio.
func (m *Module) Handle(ctx context.Context, turn contract.Turn) (contract.Outcome, error) {
	outcome, err := m.handle(ctx, turn)
	if err != nil {
		return outcome, err
	}
	m.recordLevels(ctx, turn.Input, outcome)
	return contract.OnTheRadio(m.telephony, turn.Input, m.phrased(turn.Input, outcome)), nil
}

func (m *Module) handle(ctx context.Context, turn contract.Turn) (contract.Outcome, error) {
	state, moved, err := m.currentRecord(ctx, turn)
	if err != nil {
		return contract.Outcome{}, err
	}
	outcome, err := m.dispatch(withClearedArrival(ctx, state.Arrival, state.ArrivalTransition, state.ArrivalVia), state, turn)
	if err != nil {
		return contract.Outcome{}, err
	}
	return outcome.Following(moved), nil
}

// currentRecord is what this position remembers about the aircraft, and the
// event that started it again where what it remembered was about another
// journey.
//
// The record can outlive a journey when the pilot flies another leg without
// pressing "new flight". A new clearance from Delivery is a new journey, and it
// starts from nothing. Delivery clears an aircraft only on the ground, so this
// never happens in the air.
//
// A record that has worked the aircraft and names no clearance predates
// clearances being recorded here, so it belongs to another journey too.
func (m *Module) currentRecord(ctx context.Context, turn contract.Turn) (State, []contract.DomainEvent, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return State{}, nil, err
	}
	moved, err := contract.MovedJourney(ctx, m.strips, eventClearanceWorked, state.Clearance, state.PilotTurns > 0, turn.Input, state.apply)
	return state, moved, err
}

func (m *Module) dispatch(ctx context.Context, state State, turn contract.Turn) (contract.Outcome, error) {
	switch turn.Input.Kind {
	case contract.InputPilotTranscript:
		return m.handlePilot(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputWorldChanged:
		if ended := turn.Input.WorldEvent; ended != nil && ended.Kind == contract.WorldSessionEnded {
			// The pilot pressed "new flight". A flight ID comes from the plugin
			// installation, so the next journey arrives under the same one, and
			// everything this position remembers is about the last journey.
			rec := &recorder{}
			rec.Add(eventFlightSessionEnded, flightSessionEnded{})
			return rec.Silent("center_flight_session_ended")
		}
		return m.observe(ctx, state, turn.Input)
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputCoordination:
		switch event := turn.Input.Coordination; {
		case event != nil && event.Kind == contract.CoordinationHandoffOffer:
			return m.answerOffer(ctx, state, turn.Input)
		case event != nil && event.IsHandoffAnswer():
			return m.handleOfferAnswer(ctx, state, turn.Input)
		case event != nil && event.Kind == contract.CoordinationInquiryAnswer:
			return m.inquiryAnswered(ctx, state, turn.Input)
		case event != nil && event.Kind == coordinationNoContact:
			return m.noContactHeard(ctx, state, turn.Input)
		}
		return m.handleCoordination(state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(state, turn.Input)
	case contract.InputAircraftReading:
		return m.readingAnswered(ctx, state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("center: unsupported input kind %q", turn.Input.Kind)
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
	return contract.SayIn(contract.RoleCenter, spokenFor(input), category, words, requiresReadback(category))
}

type recorder struct {
	contract.Recorder
	// identifying is "radar contact" still to be said: it goes in front of the
	// next transmission, with the element that says so, where the answer to a
	// first call is also what identifies the aircraft (firstCallAsking).
	identifying bool
}

// coordinate addresses a handoff to the next role, naming the position the
// pilot was told to contact so a call on its frequency reaches that one.
func (r *recorder) coordinate(kind string, to contract.Role, station string, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleCenter, To: to, StationID: station}, payload)
}

// speak transmits words. They are said twice: in English, which is the
// transmission's Text and what every check reads, and in the pilot's language
// where Center speaks it, which is what they hear.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.instruct(input, category, words, nil, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	if r.identifying {
		callsign := input.Flight.Callsign
		words = together(callsign, radarContactWords(callsign, input.Station.Standard()), words)
		elements, r.identifying = contract.Identified(elements...), false
	}
	// What this position said last, so a pilot asking for it again gets it.
	r.Add(eventTransmitted, transmitted{Phrase: contract.PhraseOf(words), Category: category})
	transmission := contract.Instructing(say(input, category, words), elements...)
	transmission.RequiresReadback = transmission.RequiresReadback || alertReadBack(category, elements)
	return r.Transmit(transmission, contract.AllowForSaying(transmission.Said(), timers, timerReadbackOverdue)...)
}

// readbacks is this position's readback deadline: its own timer kind and its
// own window.
var readbacks = contract.ReadbackClock{Kind: timerReadbackOverdue, Window: readbackWindow}
