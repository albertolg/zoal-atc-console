package tower

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 because an earlier Tower that decided nothing stored its
// private state as version 1. A record from it must not decode as a controller
// that believes it has cleared somebody onto a runway.
const stateSchema uint16 = 2

// Tower's own operating limits. Every one of them is a judgement about a piece
// of pavement, so they are constants in this package rather than configuration
// somebody could tune from outside the role.
const (
	// readbackWindow is how long a pilot has to read back before Tower asks
	// again. A takeoff clearance is short and the aircraft is holding a runway
	// while it goes unanswered, so this is tighter than a clearance delivery's.
	readbackWindow = 20 * time.Second
	// Reminders are bounded. The aircraft stays where it is either way, and a
	// controller repeating itself is talking over the frequency.
	maxReadbackReminders = 2

	// departureHold is how long a takeoff clearance keeps the runway when
	// nothing tells Tower the aircraft has gone. It is a backstop: an aircraft
	// observed airborne gives the runway back at once.
	departureHold = 3 * time.Minute
	// arrivalHold is longer because a landing clearance is issued while the
	// aircraft is still minutes from the threshold.
	arrivalHold = 8 * time.Minute
	// crossingHold is a taxiing aircraft crossing the pavement and clearing it.
	crossingHold = 2 * time.Minute
	// crossingHoldMargin is how long before that hold runs out an aircraft that
	// has not started is decided on again: longer than the gap between two
	// position reports.
	crossingHoldMargin = 45 * time.Second
	// underWayMargin is the same for one that has started. It is longer because
	// reports can be a minute apart, and nothing is said to the pilot.
	underWayMargin = 75 * time.Second

	// occupiedMeters is how close another aircraft has to be to the pavement
	// before Tower treats the runway as occupied. Wide enough to catch an
	// aircraft on the runway edge, tight enough that one on a parallel taxiway
	// does not stop every departure.
	occupiedMeters = 75
	// vacatedMeters is how far clear an aircraft has to be before Tower calls
	// the runway its own again. It is wider than occupiedMeters so that the
	// runway is properly clear, not marginally so.
	vacatedMeters = 150
	// onTheRunwayMeters is close enough to the centreline to be on the pavement
	// rather than near it. Half of a wide runway is about 30 metres and a hold
	// line stands back 75 or more, so this sits between them. It is separate
	// from vacatedMeters so that a crossing that has not started can be told
	// from one in progress.
	onTheRunwayMeters = 50
	// staleObservation is how old a weather report may be and still be read
	// onto a radio with a clearance.
	staleObservation = 90 * time.Minute
)

// Timer kinds Tower schedules for itself.
const timerReadbackOverdue = "tower.readback_overdue"

// Coordination kinds Tower speaks and hears. Their names and payload shapes
// belong to the exchange between the positions, not to this package.
const (
	coordinationGroundHandoff = "ground.handoff"
	// coordinationApproachHandoff is Approach passing an arrival on. It
	// carries the runway the arrival is cleared to.
	coordinationApproachHandoff = "approach.handoff"
	coordinationHandoffAccepted = "tower.handoff_accepted"
	coordinationHandoffRefused  = "tower.handoff_refused"
	coordinationHandoff         = "tower.handoff"
	// coordinationTaxiComplete tells Ground an aircraft it lent to cross a
	// runway is staying here to depart from the next one: the taxi is over.
	coordinationTaxiComplete = "tower.taxi_complete"
	// handoffForMissedApproach is an arrival that went around, given back to
	// Approach to be sequenced again.
	handoffForMissedApproach = "missed_approach"
)

// Why Ground gave this position an aircraft. A departure is a transfer and this
// position keeps it. A crossing is a loan: Tower puts the aircraft across the
// runway and gives it back on the far side with the taxi unfinished.
//
// An empty purpose is a departure, so a payload without the field never becomes
// a crossing nobody asked for.
const (
	handoffForDeparture = "departure"
	handoffForCrossing  = "crossing"
)

// runwayCoordination is the payload Ground sends and expects back.
type runwayCoordination struct {
	// Purpose is handoffForDeparture or handoffForCrossing, and Destination is
	// where the taxi was going when a crossing interrupted it, so the hand-back
	// names the runway the aircraft is still heading for rather than the one it
	// has just crossed.
	Purpose     string `json:"purpose,omitempty"`
	Destination string `json:"destination,omitempty"`
	// Intersection is the taxiway of an intersection departure the pilot asked
	// Ground for. Empty is a full-length departure.
	Intersection string `json:"intersection,omitempty"`
	// AnotherCrossing is whether Ground's route goes over another runway after
	// this one and before Destination. Nil is Ground not saying.
	AnotherCrossing *bool `json:"anotherCrossing,omitempty"`
	// Passing is set where Ground's route only goes past this runway's hold line,
	// and is the last such line on the way (passing.go).
	Passing *place `json:"passing,omitempty"`
	// RequestID is which request this answers, echoed back exactly as it
	// arrived. A runway name alone could match the answer to the wrong request
	// for the same pavement.
	RequestID string `json:"requestId,omitempty"`
	Runway    string `json:"runway"`
	Callsign  string `json:"callsign,omitempty"`
	Reason    string `json:"reason,omitempty"`
	// Distress is the flight in distress the runway is wanted for.
	Distress string `json:"distress,omitempty"`
	// SameFrequency is Ground on this position's own channel: a field
	// publishing no Ground, worked by the tower controller. Ready is the pilot
	// at the hold line asking for the runway now.
	SameFrequency bool `json:"sameFrequency,omitempty"`
	Ready         bool `json:"ready,omitempty"`
}

// Dependencies are the ports Tower holds. All are optional at construction so
// metadata and conformance tooling can build the module with no infrastructure
// at all; a live turn that needs a missing port gets a safe outcome rather than
// an invented one.
type Dependencies struct {
	// VariedPhrasing says the sentences that carry no instruction one of
	// the ways phrasebook.txt allows, chosen by the transmission. Off, every
	// sentence is said exactly as phraseology.go writes it.
	VariedPhrasing bool
	// Exchanges is the recent conversation this flight has had with the
	// console, across every position. It is read only to explain "unable":
	// which next step fits a request this position holds nothing for.
	Exchanges contract.Exchanges
	// Plans is what the pilot filed, read only to explain "unable".
	Plans contract.FlightPlans
	// Model judges what a pilot meant. It never authorizes anything.
	Model contract.LanguageModel
	// Surfaces is the field. Tower needs it to know which ends are one piece of
	// pavement and where that pavement runs.
	Surfaces contract.Surfaces
	// Runways is who has the runway. Without it Tower clears nobody onto one,
	// because a runway it cannot reserve is a runway it cannot separate.
	Runways contract.Runways
	// Stations is the published directory, for the channel an aircraft is sent
	// to next.
	Stations contract.Stations

	// Sectors is which of this field's positions for a role works an aircraft
	// where it is, at a field that publishes several. Optional: without it the
	// first published position is named.
	Sectors contract.Sectors
	// Weather is the field's own report, for the wind in a clearance.
	Weather contract.Weather
	// Field is how the field is being run. Tower owns the pavement, so the
	// runway in use is the fact it answers a pilot who names none with.
	Field contract.Configuration
	// Wake is each aircraft type's published wake turbulence category.
	// Optional: without it no departure waits for wake turbulence.
	Wake contract.WakeCategories
	// Telephony is each operator's published radio name, FAA JO 7340.2's, so a
	// callsign is said the way it is said rather than the way it is written.
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Strips is the clearance each aircraft holds. Tower reads from it the
	// departure frequency the pilot was given, the filed route and procedure,
	// and whether the aircraft is IFR. Optional: without it the departure
	// frequency comes from the published positions, and no release is asked
	// for.
	Strips contract.Strips
	// Fixes places the first fix on the cleared route, which is the side a
	// diverging initial heading turns toward. Optional: without it no heading
	// is assigned and successive departures wait for the interval.
	Fixes contract.Fixes
	// Airports is this field as published: its magnetic variation, which turns
	// a course into a heading, and its departure procedures, whose opening
	// headings are the directions this runway's departures fan out in.
	Airports contract.Airports
	// Sizes is each type's published engine class, which says whether a
	// departure will overtake a slower one ahead of it on the same course.
	Sizes contract.AircraftSizes
	// Jurisdictions is every position whose airspace contains a point, which
	// is how a departure from a field with no Departure of its own is handed to
	// the centre over it. Optional: without it that departure is told only
	// "contact Departure".
	Jurisdictions contract.Jurisdictions
	// Terrain is the ground, for the alert to an aircraft about to come too
	// close to it and for the heading given on a go-around. Optional: without
	// it there is no alert, and the go-around heading is not checked.
	Terrain contract.Terrain
}

// Module is one Tower implementation. The model judges language; this module
// remains the sole authority for every resulting ATC effect, and the runway
// authority is taken before any of them is spoken.
type Module struct {
	varied    bool
	exchanges contract.Exchanges
	plans     contract.FlightPlans
	telephony contract.Telephony
	model     contract.LanguageModel
	surfaces  contract.Surfaces
	runways   contract.Runways
	stations  contract.Stations
	sectors   contract.Sectors
	weather   contract.Weather
	// configuration is how the field is being run. The port is named for the
	// facility fact rather than for the runway, because a field's configuration
	// is what decides it.
	configuration contract.Configuration
	wake          contract.WakeCategories
	strips        contract.Strips
	fixes         contract.Fixes
	airports      contract.Airports
	sizes         contract.AircraftSizes
	covering      contract.Jurisdictions
	terrain       contract.Terrain
}

func New(deps Dependencies) *Module {
	return &Module{varied: deps.VariedPhrasing, exchanges: deps.Exchanges, plans: deps.Plans,
		strips:    deps.Strips,
		fixes:     deps.Fixes,
		airports:  deps.Airports,
		sizes:     deps.Sizes,
		telephony: deps.Telephony,
		model:     deps.Model, surfaces: deps.Surfaces, runways: deps.Runways,
		stations: deps.Stations, sectors: deps.Sectors, weather: deps.Weather, configuration: deps.Field,
		wake: deps.Wake, covering: deps.Jurisdictions, terrain: deps.Terrain,
	}
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleTower,
		Name:        "Tower",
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
// event that started it again where the record was about another airport. A
// flight keeps one ID for the whole journey, so without this the tower it lands
// at would act on what the tower it left had done. The record only moves for an
// aircraft on the frequency: position reports are filed under the nearest
// airport, and passing one is not working it.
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
			// A flight ID follows the plugin installation, so the pilot's next
			// journey arrives under the same ID and everything remembered here
			// is about the last one.
			//
			// The runway this flight held is released first, or other aircraft
			// would wait out the hold's expiry. An ended session arrives with
			// no station, so the airport is the one on the record.
			at := turn.Input
			if at.Station.Facility == "" {
				at.Station.Facility = state.Facility
			}
			m.give(ctx, at, state.HoldsPavement)
			if state.Clearance != nil && state.Clearance.Kind == ClearanceLineUp {
				m.giveSpot(ctx, at, state.Clearance.Runway)
			}
			rec := &recorder{}
			rec.Add(eventFlightSessionEnded, flightSessionEnded{})
			return rec.Silent("tower_flight_session_ended")
		}
		alert, said, cleared, err := m.terrainAlert(ctx, state, turn.Input)
		if said || err != nil {
			return alert, err
		}
		outcome, err := m.observe(ctx, state, turn.Input)
		if err != nil {
			return outcome, err
		}
		outcome.Events = append(outcome.Events, cleared...)
		return m.announceRunwayChange(ctx, turn.Input, outcome), nil
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputCoordination:
		return m.handleCoordination(ctx, state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(ctx, state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("tower: unsupported input kind %q", turn.Input.Kind)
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

// say builds a Tower transmission. The category decides through Tower's own
// table whether a readback is required, so no clearance can go out without one.
func say(input contract.Input, category contract.TransmissionCategory, words contract.Words) *contract.Transmission {
	return contract.SayIn(contract.RoleTower, spokenFor(input), category, words, requiresReadback(category))
}

// recorder accumulates one turn's events and coordination so a policy branch
// can record a decision where it is made, instead of threading encoding errors
// back through every return.
type recorder struct {
	contract.Recorder
	// blocker is the flight a refused runway was held by, and blockedOn the
	// pavement, for an aircraft in distress to ask it of (priority.go).
	blocker, blockedOn string
}

// coordinate answers or addresses another controller.
func (r *recorder) coordinate(kind string, to contract.Role, payload runwayCoordination) {
	r.coordinateAt(kind, to, "", payload)
}

// coordinateAt addresses a named position, so the handoff reaches the one the
// pilot was told to contact. Without a station it can go to another position
// that worked the aircraft earlier.
func (r *recorder) coordinateAt(kind string, to contract.Role, station string, payload runwayCoordination) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleTower, To: to, StationID: station}, payload)
}

// speak finishes the turn with something said on the radio. The words are kept
// in English, which is the transmission's Text and what every check reads, and
// in the pilot's language where this position speaks it, which is what they
// hear.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.instruct(input, category, words, nil, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	transmission := contract.Instructing(say(input, category, words), elements...)
	if category == contract.CategoryClearance {
		// Out of line before this position would say it again (result_overdue.go).
		transmission.StaleAt = input.Since().Add(clearanceSayable)
	}
	return r.Transmit(transmission, contract.AllowForSaying(transmission.Said(), timers, timerReadbackOverdue)...)
}

// noField records why Tower cannot see the field and stands the pilot by. Tower
// without a diagram does not know which ends are one runway, and a clearance
// onto pavement it cannot identify separates nobody from anything.
func (r *recorder) noField(input contract.Input, reason string) (contract.Outcome, error) {
	r.Add(eventFieldUnavailable, fieldUnavailable{Airport: input.Station.Facility, Reason: reason})
	return r.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
}

// readbacks is this position's readback deadline: its own timer kind and its
// own window.
var readbacks = contract.ReadbackClock{Kind: timerReadbackOverdue, Window: readbackWindow}
