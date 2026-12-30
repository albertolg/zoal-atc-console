package ground

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const stateSchema uint16 = 6

const (
	// readbackWindow is how long a pilot has to read back before Ground asks
	// again, measured from the moment they could have finished hearing the
	// instruction. Long enough for a pilot who is busy, short enough that an
	// unacknowledged hold short does not sit unnoticed.
	readbackWindow = 20 * time.Second

	// handoffWindow is how long Ground waits for Tower to take the aircraft
	// before sending it anyway.
	//
	// A transfer of communications belongs after the receiving controller has
	// the aircraft (FAA JO 7110.65 2-1-14), and that coordination is one hop
	// across Redis. The wait is bounded because a facility hosting no Tower
	// would otherwise leave every departure at the hold short with nothing
	// said.
	handoffWindow = 5 * time.Second
	// requestWindow is how long Ground remembers the pilot-supplied pieces of
	// an unfinished taxi request. It matches Delivery's conversation window:
	// long enough to look up a missing detail, bounded so an old gate or runway
	// cannot attach itself to a later request.
	requestWindow = 5 * time.Minute
	// Reminders are bounded so that Ground does not block the frequency by
	// repeating one instruction forever.
	maxReadbackReminders = 2
	// locatedMeters is how far from a charted place the console will still
	// claim to know where an aircraft is. Beyond it Ground asks rather than
	// routing from the wrong place.
	locatedMeters = 250
	// arrivedMeters is how close to a holding position an aircraft has to be
	// before Ground calls it arrived.
	//
	// It is wider than the incursion distance. A hold node is the end of a taxi
	// segment in the airport's own data, an airliner stops with its nose at the
	// line and reports a datum well behind it, and the diagram and the
	// simulator do not agree to the metre. Too tight a limit leaves an aircraft
	// at the hold short that is never seen to arrive.
	arrivedMeters = 150
	// arrivedBelowKts is the groundspeed under which an aircraft at the hold
	// line has stopped rather than is still rolling up to it.
	arrivedBelowKts = 3
	// offRouteMeters is how far from its taxi route an aircraft has to be
	// before Ground takes it to have gone another way. A taxiway is about
	// twenty metres wide and the route runs between nodes that do not follow
	// every curve, so less than this is still on the route.
	offRouteMeters = 75
	// incursionMeters arms the alert near the pavement rather than on the
	// centreline, where it would come too late.
	incursionMeters = 60
	// incursionClearMeters rearms it once the aircraft is properly clear, with
	// enough hysteresis that one aircraft sitting at the hold line does not
	// alternate between alerted and clear on every telemetry tick.
	incursionClearMeters = 120
)

// Timer kinds Ground schedules for itself. The runtime carries them; what they
// mean and what happens when they fire is entirely local.
const (
	timerReadbackOverdue = "ground.readback_overdue"
	timerHandoffOverdue  = "ground.handoff_overdue"
)

// Coordination kinds Ground speaks with Tower.
//
// Ground owns no runway, so a crossing is a handoff. Ground gives the aircraft
// to Tower at the hold line; Tower owns both the runway and the radio, says the
// clearance itself, and hands the aircraft back when it is across. One
// controller holds the clearance throughout, so it cannot be granted by one
// position and left unspoken by another. A Tower implementation answers in the
// same payload shape.
const (
	coordinationHandoff         = "ground.handoff"
	coordinationHandoffAccepted = "tower.handoff_accepted"
	coordinationHandoffRefused  = "tower.handoff_refused"
	// coordinationTowerHandoff is Tower giving the aircraft back after a
	// crossing. Ground picks the taxi up where it left off.
	coordinationTowerHandoff = "tower.handoff"
	// coordinationTaxiComplete is Tower keeping an aircraft it crossed to
	// depart from the next runway: the taxi this position lent it out of is
	// over.
	coordinationTaxiComplete = "tower.taxi_complete"
)

// Why an aircraft is being given to Tower. A departure is a transfer: Tower
// works the aircraft from there. A crossing is a loan: Tower takes it across
// the runway and gives it back with the taxi unfinished.
const (
	handoffForDeparture = "departure"
	handoffForCrossing  = "crossing"
)

// crossingCoordination is the payload Ground sends and expects back.
type crossingCoordination struct {
	Runway   string `json:"runway"`
	Callsign string `json:"callsign,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// RequestID is which of Tower's questions this belongs to (way_back.go).
	RequestID string `json:"requestId,omitempty"`
	// Purpose is why the aircraft is being handed over: handoffForDeparture or
	// handoffForCrossing. Empty is read as a departure, for coordination from
	// consoles that do not send the field.
	Purpose string `json:"purpose,omitempty"`
	// Destination is where the taxi was going when it was interrupted, carried
	// so Tower's hand-back names the runway the aircraft is still heading for
	// rather than the one it has just crossed.
	Destination string `json:"destination,omitempty"`
	// Intersection is the taxiway of the intersection departure the pilot
	// asked for, so Tower clears the takeoff from where the aircraft is. Empty
	// is a full-length departure, and nothing is said about an intersection.
	Intersection string `json:"intersection,omitempty"`
	// AnotherCrossing says whether the route goes over another runway after this
	// one and before the runway it departs from. Tower keeps the aircraft to
	// depart only where it does not. Nil says nothing about it: a taxi that is not
	// to a runway, or none at all.
	AnotherCrossing *bool `json:"anotherCrossing,omitempty"`
	// Passing is set where the route goes past this runway's hold line and never
	// over the runway or the line of it: the last such hold line on the way. Tower
	// then says "proceed past" and not "cross".
	Passing *linePlace `json:"passing,omitempty"`
	// SameFrequency says Tower is on this position's own channel: one
	// controller works both, so the pilot hears no transfer and Tower does not
	// greet them as a new call.
	SameFrequency bool `json:"sameFrequency,omitempty"`
	// Ready says the pilot is at the hold line and asking for the runway now,
	// so on a shared channel Tower answers without waiting for the pilot to ask
	// again.
	Ready bool `json:"ready,omitempty"`
}

// Dependencies are the ports Ground holds. All are optional at construction, so
// metadata and conformance tooling can build the module with no infrastructure.
// A live turn that needs a missing port gets a safe outcome.
type Dependencies struct {
	// VariedPhrasing says the sentences that carry no instruction one of
	// the ways phrasebook.txt allows, chosen by the transmission. Off, every
	// sentence is said exactly as phraseology.go writes it.
	VariedPhrasing bool
	// Exchanges is the recent conversation this flight has had with the
	// console, across every position. It is read only to explain "unable":
	// which next step fits a request this position holds nothing for.
	Exchanges contract.Exchanges
	// Plans is what the pilot filed. It informs the runway in use, whether a
	// flight is departing this field, and the explanation of "unable".
	Plans contract.FlightPlans
	// Model judges what a pilot meant. It never authorizes anything.
	Model contract.LanguageModel
	// Surfaces is the airport diagram. Without it Ground can talk to a pilot
	// but cannot taxi them anywhere.
	Surfaces contract.Surfaces
	// Airports is the field as published, read for the country it is in, which
	// decides whose phraseology Ground uses (docs/national-standards.md).
	Airports contract.Airports
	// Stations is the published position directory, so a handoff can name the
	// channel the field publishes for Tower instead of only naming Tower.
	Stations contract.Stations

	// Sectors is which of this field's positions for a role works an aircraft
	// where it is, at a field that publishes several. Without it the channel is
	// chosen from Stations and Airspace alone.
	Sectors contract.Sectors
	// Field is how the field is being run. It supplies the runway in use for a
	// pilot who asks to taxi without naming one.
	Field contract.Configuration
	// Weather is the field's own report. Its wind says whether a departure in line may
	// keep a runway the field has stopped using. Without it, it may not.
	Weather contract.Weather
	// Airspace answers who owns the airspace at a point. Ground uses it to
	// choose between several published frequencies for one role.
	Airspace contract.Airspace
	// Zones is shared movement authority: whether the pavement a route needs
	// has already been given to somebody else. This flight's private state
	// cannot answer that. Without it Ground still taxis aircraft, but two
	// consoles cannot agree.
	Zones contract.SurfaceZones
	// Telephony is each operator's published radio name (FAA JO 7340.2).
	// Without it a callsign is spoken as written.
	Telephony contract.Telephony
	// Sizes, Wake and Stands are what an arrival's gate is chosen from: the
	// aircraft's published wingspan, its wake category, and the shared record
	// of which gates are already held. All optional; without them a gate is
	// chosen from what the field publishes alone, and two consoles cannot
	// agree on who has one.
	Sizes  contract.AircraftSizes
	Wake   contract.WakeCategories
	Stands contract.Stands
}

// Module is one Ground controller implementation. The model judges language and
// the diagram supplies the field; this module remains the sole authority for
// every resulting ATC effect.
type Module struct {
	varied        bool
	exchanges     contract.Exchanges
	plans         contract.FlightPlans
	telephony     contract.Telephony
	model         contract.LanguageModel
	surfaces      contract.Surfaces
	airports      contract.Airports
	stations      contract.Stations
	sectors       contract.Sectors
	configuration contract.Configuration
	weather       contract.Weather
	zones         contract.SurfaceZones
	airspace      contract.Airspace
	sizes         contract.AircraftSizes
	wake          contract.WakeCategories
	stands        contract.Stands
}

func New(deps Dependencies) *Module {
	return &Module{varied: deps.VariedPhrasing, exchanges: deps.Exchanges, plans: deps.Plans,
		telephony: deps.Telephony,
		model:     deps.Model, surfaces: deps.Surfaces, airports: deps.Airports,
		stations: deps.Stations, sectors: deps.Sectors, configuration: deps.Field,
		weather: deps.Weather, zones: deps.Zones, airspace: deps.Airspace,
		sizes: deps.Sizes, wake: deps.Wake, stands: deps.Stands,
	}
}

func (*Module) Definition() contract.Definition {
	return contract.Definition{
		Role:        contract.RoleGround,
		Name:        "Ground",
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
	outcome = contract.OnTheRadio(m.telephony, turn.Input, m.phrased(turn.Input, outcome))
	if strings.TrimSpace(turn.Input.Flight.Callsign) == "" {
		outcome = addressedAsHeard(turn.State, outcome)
	}
	return outcome, nil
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
	if outcome, err = afterWhatWasSaid(state, turn.Input, outcome); err != nil {
		return contract.Outcome{}, err
	}
	return outcome.Following(moved), nil
}

// currentRecord is what this position remembers about the aircraft, and the
// event that started it again where what it remembered was about another
// airport.
//
// A flight keeps one ID for its whole journey, so the record says which field
// it is about, and an aircraft on this position's frequency at another field
// starts from nothing. Only on the frequency: position reports are filed under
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
		outcome, err := m.observe(ctx, state, turn.Input)
		if err != nil {
			return outcome, err
		}
		return m.announceRunwayChange(ctx, turn.Input, outcome), nil
	case contract.InputTimerFired:
		return m.handleTimer(ctx, state, turn.StateVersion, turn.Input)
	case contract.InputCoordination:
		if call, carried := callForGround(turn.Input); carried {
			return m.passedCall(ctx, state, turn.StateVersion, call)
		}
		return m.handleCoordination(ctx, state, turn.Input)
	case contract.InputDeliveryResult:
		return m.handleDelivery(ctx, state, turn.Input)
	default:
		return contract.Outcome{}, fmt.Errorf("ground: unsupported input kind %q", turn.Input.Kind)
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

// field is the airport this station works, indexed for one turn. The second
// return is why there is no diagram, which callers record as an event because
// it explains everything Ground then declines to do.
func (m *Module) field(ctx context.Context, input contract.Input) (*diagram, string) {
	surface, issue := contract.SurfaceOf(ctx, m.surfaces, input.Station)
	if issue != "" {
		return nil, issue
	}
	d := newDiagram(surface)
	d.noseGearAhead = func(designator string) float64 {
		if m.sizes == nil || designator == "" {
			return 0
		}
		size, _ := m.sizes.AircraftSize(ctx, designator)
		return size.NoseGearAheadMeters()
	}
	return d, ""
}

// channelFor is what a role transmits on at this field, or zero where nothing
// is published for it.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) contract.FrequencyHz {
	if m.stations == nil || input.Station.Facility == "" {
		return 0
	}
	// The field's own answer first, where it publishes several positions for
	// this role and their names say which part of the aerodrome each works.
	if station, found := contract.WorkingPosition(ctx, m.sectors, contract.SectorQuery{Flight: input.Flight.ID, Facility: input.Station.Facility, Role: role, At: input.World.Ownship}); found {
		return station.FrequencyHz
	}
	// Distinct channels, not distinct positions: a field may publish one role
	// from several positions that all name the same frequency, and then there
	// is nothing to choose between.
	var channel contract.FrequencyHz
	for _, station := range contract.PositionsFor(ctx, m.stations, input.Station.Facility, role) {
		if channel != 0 && station.FrequencyHz != channel {
			// Several frequencies for one role, and the field's own names did
			// not settle it. Next is the published boundary: whoever owns the
			// airspace the aircraft is in.
			if owner := m.owningChannel(ctx, input, role); owner != 0 {
				return owner
			}
			// With nothing left to choose by, name the first published. Every
			// frequency published for a role reaches that role, because routing
			// goes by the one the pilot transmits on.
			return channel
		}
		channel = station.FrequencyHz
	}
	return channel
}

// offeredTower is the channel of the Tower position this aircraft was offered
// to. It is remembered because the field may answer a later lookup with another
// position, which was told nothing.
func (m *Module) offeredTower(ctx context.Context, state State, input contract.Input) contract.FrequencyHz {
	if state.TowerChannel != 0 {
		return state.TowerChannel
	}
	return m.channelFor(ctx, input, contract.RoleTower)
}

// owningChannel is the frequency of the position that owns the airspace where
// this aircraft is, or zero where there is no airspace data or the owner has a
// different role.
func (m *Module) owningChannel(ctx context.Context, input contract.Input, role contract.Role) contract.FrequencyHz {
	if m.airspace == nil {
		return 0
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return 0
	}
	owner, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL)
	if err != nil || !found || owner.Role != role {
		return 0
	}
	return owner.FrequencyHz
}

// inUse is the runway the field is working, or "" when the console cannot say.
// The field's published flows and reported weather decide it, not Ground.
func (m *Module) inUse(ctx context.Context, input contract.Input) string {
	if m.configuration == nil || input.Station.Facility == "" {
		return ""
	}
	choice, chosen, err := m.configuration.InUse(ctx, input.Station.Facility, contract.FiledQuery(ctx, m.plans, input.Flight.ID, input.Station.Facility, contract.DepartureQuery(input)))
	if err != nil || !chosen {
		return ""
	}
	return choice.Runway
}

// fieldRunway is the runway the field as a whole is using, the same for every
// aircraft, or nothing where it is not known.
func (m *Module) fieldRunway(ctx context.Context, input contract.Input) string {
	if m.configuration == nil || input.Station.Facility == "" {
		return ""
	}
	choice, chosen, err := m.configuration.InUse(ctx, input.Station.Facility, contract.RunwayQuery{Operation: contract.RunwayForField})
	if err != nil || !chosen {
		return ""
	}
	return choice.Runway
}

// say builds a Ground transmission. Whether it needs a readback is decided by
// its category, so no clearance can be sent without one.
func say(input contract.Input, category contract.TransmissionCategory, words contract.Words) *contract.Transmission {
	return contract.SayIn(contract.RoleGround, spokenFor(input), category, words, requiresReadback(category))
}

// recorder accumulates one turn's events and coordination so a policy branch
// can record a decision where it is made, instead of threading encoding errors
// back through every return.
type recorder struct {
	contract.Recorder
	// refused is the pavement that kept a taxi from being given, for planning it
	// again round that. It is not recorded.
	refused []contract.SurfaceZone
	// trial is a taxi planned to see whether it can be given. Where it cannot, what
	// it says is thrown away and the aircraft stays on the taxi it has, so its
	// pavement stays with it (holdRequest). It is not recorded.
	trial bool
	// reached is the pavement taken to see whether the gate chosen can be reached
	// (reachFrom). Without a route to it, it goes back (taxiAround). It is not recorded.
	reached []string
}

// coordinate addresses another controller. Ground sends these to ask for
// something it has no authority to grant itself.
func (r *recorder) coordinate(kind string, to contract.Role, payload crossingCoordination) {
	r.coordinateAt(kind, to, "", payload)
}

// coordinateAt addresses the position the pilot will be told to contact,
// rather than whichever one last worked the aircraft in that role.
func (r *recorder) coordinateAt(kind string, to contract.Role, station string, payload crossingCoordination) {
	r.Tell(contract.CoordinationEffect{Kind: kind, From: contract.RoleGround, To: to, StationID: station}, payload)
}

// speak finishes the turn with something said on the radio. The words are
// carried twice: in English, which is the transmission's Text and what every
// check reads, and in the pilot's language where this position speaks it.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	transmission := say(input, category, words)
	return r.Transmit(transmission, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.Transmit(contract.Instructing(say(input, category, words), elements...), timers...)
}

// noDiagram records why Ground cannot see the field and tells the pilot to
// stand by, because a route invented without a diagram could lead onto a
// runway.
func (r *recorder) noDiagram(input contract.Input, reason string) (contract.Outcome, error) {
	r.Add(eventSurfaceUnavailable, surfaceUnavailable{Airport: input.Station.Facility, Reason: reason})
	return r.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
}

// readbackTimer is when Ground will ask again for a readback it has not had.
// The deadline is the window plus the time the words take to say, counted from
// at, so the pilot has the whole window after hearing them.
//
// spoken may be nil where the caller does not have it; the deadline is then
// just the window.
func readbackTimer(id string, at time.Time, spoken contract.Words) contract.TimerChange {
	return contract.TimerChange{
		ID: contract.ReadbackTimerID(id), Kind: timerReadbackOverdue,
		Deadline: at.Add(contract.SayingFor(spoken.In(contract.LanguageEnglish)) + readbackWindow),
	}
}

func handoffTimer(id string, at time.Time) contract.TimerChange {
	return contract.TimerChange{
		ID: handoffTimerID(id), Kind: timerHandoffOverdue, Deadline: at.Add(handoffWindow),
	}
}

func cancelHandoffTimer(id string) contract.TimerChange {
	return contract.TimerChange{ID: handoffTimerID(id), Kind: timerHandoffOverdue, Cancel: true}
}

func handoffTimerID(runway string) string { return "handoff:" + runway }

func cancelReadbackTimer(id string) contract.TimerChange {
	return contract.TimerChange{ID: contract.ReadbackTimerID(id), Kind: timerReadbackOverdue, Cancel: true}
}

func sameRunway(left, right string) bool {
	normalized := contract.NormalizeRunway(left)
	return normalized != "" && normalized == contract.NormalizeRunway(right)
}
