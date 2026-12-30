package oceanic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 because version 1 was the private state of an Oceanic that
// decided nothing.
const stateSchema uint16 = 2

const (
	readbackWindow       = 30 * time.Second
	maxReadbackReminders = 2

	altitudeFloorFt   = 1000
	altitudeCeilingFt = 60000
	// verifyToleranceFt is how far a reported level may be from the observed
	// one and still count as the same. It allows for a pilot climbing or
	// descending through the level they report.
	verifyToleranceFt = 700
)

const timerReadbackOverdue = "oceanic.readback_overdue"

// coordinationHandoff is Oceanic passing an aircraft on at the edge of its
// area. What arrives from a centre is recorded rather than answered.
const coordinationHandoff = "oceanic.handoff"

type handoff struct {
	Callsign   string `json:"callsign,omitempty"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	// Emergency is "distress" or "urgency" for an aircraft in one, and
	// Problem what the pilot said is wrong, so the position taking it gives it
	// priority without asking again.
	Emergency string `json:"emergency,omitempty"`
	Problem   string `json:"problem,omitempty"`
}

// Dependencies are the ports Oceanic holds.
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
	// Airspace is the published area. No file the simulator ships has oceanic
	// control areas, so these come from the console's own table, versioned into
	// the dataset like the rest.
	Airspace contract.Airspace
	// Jurisdictions is every position whose airspace contains a point. Where two
	// published areas overlap, the aircraft stays with this position while one
	// of them is its own: airspace is delegated to one controller at a time,
	// and an aircraft is handed off before it enters the next one's (FAA JO
	// 7110.65 2-1-14, 5-4-5). Optional: without it the smallest volume decides.
	Jurisdictions contract.Jurisdictions
	// Telephony is each operator's published radio name, FAA JO 7340.2's, so a
	// callsign is said the way it is said rather than the way it is written.
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Strips is the clearance each flight was given. Oceanic reads only which
	// clearance it is, so a new journey under the same flight starts from
	// nothing. Optional: without it a record lasts until "new flight".
	Strips contract.Strips
}

// Module is one Oceanic implementation.
type Module struct {
	varied    bool
	exchanges contract.Exchanges
	plans     contract.FlightPlans
	telephony contract.Telephony
	model     contract.LanguageModel
	airspace  contract.Airspace
	covering  contract.Jurisdictions
	strips    contract.Strips
}

func New(deps Dependencies) *Module {
	return &Module{varied: deps.VariedPhrasing, exchanges: deps.Exchanges, plans: deps.Plans, model: deps.Model, airspace: deps.Airspace, covering: deps.Jurisdictions, telephony: deps.Telephony, strips: deps.Strips}
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleOceanic,
		Name:        "Oceanic",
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
	state, moved, err := m.currentRecord(ctx, turn)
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
// event that starts it again where that was about another journey.
//
// A flight keeps one ID across journeys, so a new clearance from Delivery is
// what marks a new one, and the record then starts from nothing. Delivery
// clears an aircraft only on the ground, so this never happens in the air.
//
// A record that has worked the aircraft but names no clearance also belongs to
// an earlier journey, and is dropped too.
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
			// The pilot pressed "new flight". The flight ID is the plugin
			// installation, so the next journey arrives under the same ID, and
			// everything remembered here, a handoff given included, is about
			// the last one.
			rec := &recorder{}
			rec.Add(eventFlightSessionEnded, flightSessionEnded{})
			return rec.Silent("oceanic_flight_session_ended")
		}
		return m.observe(ctx, state, turn.Input)
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputCoordination:
		switch event := turn.Input.Coordination; {
		case event != nil && event.Kind == contract.CoordinationHandoffOffer:
			return m.answerOffer(ctx, turn.Input)
		case event != nil && event.IsHandoffAnswer():
			return m.handleOfferAnswer(state, turn.Input)
		}
		return m.handleCoordination(state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("oceanic: unsupported input kind %q", turn.Input.Kind)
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

type recorder struct {
	contract.Recorder
	// acknowledging is the acknowledgement of a position report still to be
	// said: it goes in front of the next transmission, where the report came
	// with a level request and both are answered at once (reportAsking).
	acknowledging contract.Words
}

// coordinate addresses a handoff to the next role, naming the position the
// pilot was told to contact so a call on its frequency reaches that one.
func (r *recorder) coordinate(kind string, to contract.Role, station string, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleOceanic, To: to, StationID: station}, payload)
}

// speak says the words in English, which is the transmission's Text and what
// every check reads, and in the pilot's language where Oceanic speaks it, which
// is what they hear.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.instruct(input, category, words, nil, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	if r.acknowledging != nil {
		words, r.acknowledging = contract.Together(input.Flight.Callsign, r.acknowledging, words), nil
	}
	transmission := contract.Instructing(contract.SayIn(contract.RoleOceanic, spokenFor(input), category, words, requiresReadback(category)), elements...)
	return r.Transmit(transmission, contract.AllowForSaying(transmission.Said(), timers, timerReadbackOverdue)...)
}

// readbacks is this position's readback deadline: its own timer kind and its
// own window.
var readbacks = contract.ReadbackClock{Kind: timerReadbackOverdue, Window: readbackWindow}

// owner is the position the published area gives the airspace at the aircraft's
// position and the given altitude.
func (m *Module) owner(ctx context.Context, input contract.Input, altitudeFt float64) (contract.StationView, bool) {
	if m.airspace == nil {
		return contract.StationView{}, false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.StationView{}, false
	}
	station, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, altitudeFt)
	if err != nil || !found {
		return contract.StationView{}, false
	}
	if terminalRole(station.Role) && ownship.AltitudeFtMSL > lowTransitFt && !m.destinationIs(ctx, input, station.Facility) {
		// Another field's approach, from the levels this position works. The
		// centre covering the same point takes the aircraft, and where there is
		// none it stays here.
		if m.covering != nil {
			covering, err := m.covering.Covering(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg, altitudeFt)
			if err == nil {
				for _, candidate := range covering {
					if candidate.Role == contract.RoleCenter && !mine(candidate, input) && candidate.FrequencyHz != 0 {
						return candidate, true
					}
				}
			}
		}
		return contract.StationView{}, false
	}
	if m.covering == nil || (station.Role != contract.RoleOceanic && station.Role != contract.RoleCenter) {
		// A terminal area is delegated airspace, and is its controller's.
		return station, true
	}
	covering, err := m.covering.Covering(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg, altitudeFt)
	if err != nil {
		return station, true
	}
	for _, candidate := range covering {
		if (candidate.Role == contract.RoleOceanic || candidate.Role == contract.RoleCenter) && mine(candidate, input) {
			// Another area overlapping this one's own is not a boundary.
			return candidate, true
		}
	}
	return station, true
}

func mine(station contract.StationView, input contract.Input) bool {
	return station.ID == input.Station.ID ||
		(station.Facility != "" && station.Facility == input.Station.Facility)
}

// lowTransitFt is the altitude at and below which an aircraft crossing a
// terminal area that is not its destination's is that area's to work.
const lowTransitFt = 10000

func terminalRole(role contract.Role) bool {
	return role == contract.RoleApproach || role == contract.RoleDeparture
}

// destinationIs reports whether a field is where this aircraft is going, or
// whether nothing says where it is going.
func (m *Module) destinationIs(ctx context.Context, input contract.Input, facility string) bool {
	if m.strips == nil {
		return true
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !onTheBoard || strings.TrimSpace(strip.DestinationICAO) == "" {
		return true
	}
	return strings.EqualFold(strip.DestinationICAO, facility)
}
