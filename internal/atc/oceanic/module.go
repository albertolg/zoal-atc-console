package oceanic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stateSchema is 2 rather than 1 because an Oceanic that decided nothing
// shipped first, and its private state was also version 1.
const stateSchema uint16 = 2

const (
	readbackWindow       = 30 * time.Second
	maxReadbackReminders = 2

	altitudeFloorFt   = 1000
	altitudeCeilingFt = 60000
	// verifyToleranceFt is how far a reported level may be from the observed
	// one and still be the same level. A pilot reporting a level they are
	// climbing through is not reporting the wrong one; a pilot two thousand
	// feet from where they say they are is.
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
	// Airspace is the published area. Oceanic control areas are in no file the
	// simulator ships, so these come from the console's own table, versioned
	// into the dataset like everything else.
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
// event that started it again where what it remembered was about another
// journey.
//
// A record about another journey is not this one's. Flown CYYZ to CYUL and then
// CYUL to LOWW without "new flight", Montreal Center still held the first leg
// (its arrival, its handoff to Approach, its identification) and answered the
// second leg's check-in "roger". A new clearance from Delivery is a new
// journey, and it starts from nothing. Delivery clears an aircraft only on the
// ground, so this never fires in the air.
//
// A record that has worked the aircraft and names no clearance is about a
// journey from before clearances were recorded here, so it is not this one's
// either. Out of CYUL for KMIA, Center's record of the HABBS7 arrival into CYUL
// took the new clearance as its own and answered "request direct FAWNS" with
// "contact Montreal Arrival".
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
			// The pilot pressed "new flight". A console knows a flight by its
			// plugin installation, so the next journey arrives under the same
			// flight ID, and everything this position remembers is about the
			// last one. Out of Ottawa, Departure answered a check-in with
			// "contact Toronto Center one two four point zero two five": the
			// handoff it had given the same aircraft leaving Toronto an hour
			// before.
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

type recorder struct{ contract.Recorder }

// coordinate addresses a handoff to the next role, naming the position the
// pilot was told to contact so a call on its frequency reaches that one.
func (r *recorder) coordinate(kind string, to contract.Role, station string, payload handoff) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleOceanic, To: to, StationID: station}, payload)
}

// The words are said twice: in English, which is the transmission's Text and
// what every check reads, and in the pilot's language where Oceanic speaks
// it, which is what they hear.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.instruct(input, category, words, nil, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	transmission := contract.Instructing(contract.SayIn(contract.RoleOceanic, spokenFor(input), category, words, requiresReadback(category)), elements...)
	return r.Transmit(transmission, contract.AllowForSaying(transmission.Said(), timers, timerReadbackOverdue)...)
}

// readbacks is this position's readback deadline: its own timer kind and its
// own window.
var readbacks = contract.ReadbackClock{Kind: timerReadbackOverdue, Window: readbackWindow}

// owner is who the published area says is working the sky at a position and
// altitude.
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
		// Another field's approach, from the levels this position works.
		// Inbound to Auckland at FL390, Auckland Oceanic handed AC21 to
		// Gisborne Approach, 349 miles away (C72). The centre under the sky
		// takes it, and where none does it stays here.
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
