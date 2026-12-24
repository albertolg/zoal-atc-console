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
	// the aircraft (FAA JO 7110.65 2-1-14), and this console can wait for that
	// because the coordination is one hop across Redis. What it cannot do is
	// wait forever: a facility hosting no Tower at all would leave every
	// departure parked at the hold short with nothing said. So the wait is
	// short, and running out of it sends the aircraft rather than stranding it.
	handoffWindow = 5 * time.Second
	// requestWindow is how long Ground remembers the pilot-supplied pieces of
	// an unfinished taxi request. It matches Delivery's conversation window:
	// long enough to look up or report a missing detail, bounded so an old gate
	// or runway cannot silently attach itself to a later movement request.
	requestWindow = 5 * time.Minute
	// Reminders are bounded. A controller who repeats the same instruction
	// forever is transmitting over everybody else on the frequency.
	maxReadbackReminders = 2
	// locatedMeters is how far from a charted place the console will still
	// claim to know where an aircraft is. Beyond it Ground asks rather than
	// guesses, because a route from the wrong stand is a route to nowhere.
	locatedMeters = 250
	// arrivedMeters is how close to a holding position an aircraft has to be
	// before Ground calls it arrived.
	//
	// Wider than the incursion trip, because this decides that somebody has got
	// where they were going rather than that they have gone somewhere they
	// should not, and the two errors cost opposite things. It is also wider
	// than it looks it needs to be: a hold node is the end of a taxi segment in
	// the airport's own data, an airliner stops with its nose at the line and
	// reports the position of its datum well behind that, and the diagram and
	// the simulator do not agree to the metre. Measured too tightly, an
	// aircraft parks at the hold short and is never seen to arrive — which is
	// what happened on the flight this number was widened for.
	arrivedMeters = 150
	// arrivedBelowKts is the groundspeed under which an aircraft at the hold
	// line has stopped rather than is still rolling up to it.
	arrivedBelowKts = 3
	// offRouteMeters is how far from its taxi route an aircraft has to be
	// before Ground takes it to have gone another way. A taxiway is about
	// twenty metres wide and the route runs along its centreline between
	// nodes that do not follow every curve, so less than this is an aircraft
	// on the route it was given.
	offRouteMeters = 75
	// incursionMeters arms the alert near the pavement, not on the centreline:
	// by the time an aircraft is on the middle of a runway, saying so is late.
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
// Ground owns no pavement, and it no longer speaks for the position that does.
//
// A runway crossing used to be a round trip: Ground asked, Tower answered
// Ground, and Ground said the words. That gave two controllers joint custody of
// one clearance, and it is how a live aircraft came to sit at a hold line for a
// crossing Tower had already approved — the approval reached Ground on a
// coordination whose station resolved to a frequency the aircraft was not on,
// so the clearance was built and never spoken. Nothing in either controller was
// wrong; the clearance simply died between them.
//
// So a crossing is a handoff now. Ground gives the aircraft to Tower at the
// hold line, Tower owns both the pavement and the radio and says the words
// itself, and hands back when the aircraft is across. These are the whole of
// that, and the payload shape is the one a Tower implementation has to answer
// in.
const (
	coordinationHandoff         = "ground.handoff"
	coordinationHandoffAccepted = "tower.handoff_accepted"
	coordinationHandoffRefused  = "tower.handoff_refused"
	// coordinationTowerHandoff is Tower giving the aircraft back, which is what
	// the far side of a crossing sounds like from here. Ground picks the taxi
	// up where it left off.
	coordinationTowerHandoff = "tower.handoff"
	// coordinationTaxiComplete is Tower keeping an aircraft it crossed to
	// depart from the next runway: the taxi this position lent it out of is
	// over.
	coordinationTaxiComplete = "tower.taxi_complete"
)

// Why an aircraft is being given to Tower, which decides what Tower does with
// it and what happens afterwards.
//
// A departure is a transfer: Tower works the aircraft from there. A crossing is
// a loan: Tower takes it, puts it across the pavement it owns, and gives it
// back with the taxi unfinished. Ground has to know which it made, because only
// one of them expects the aeroplane to come back.
const (
	handoffForDeparture = "departure"
	handoffForCrossing  = "crossing"
)

// crossingCoordination is the payload Ground sends and expects back.
type crossingCoordination struct {
	Runway   string `json:"runway"`
	Callsign string `json:"callsign,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Purpose is why the aircraft is being handed over: handoffForDeparture or
	// handoffForCrossing. Tower reads it to know whether it is taking the
	// aircraft or borrowing it.
	//
	// An empty purpose is a departure, because that is what every handoff was
	// before this and an older console's coordination must not become a
	// crossing nobody asked for.
	Purpose string `json:"purpose,omitempty"`
	// Destination is where the taxi was going when it was interrupted, carried
	// so Tower's hand-back names the runway the aircraft is still heading for
	// rather than the one it has just crossed.
	Destination string `json:"destination,omitempty"`
	// Intersection is the taxiway of the intersection departure the pilot
	// asked for, so Tower clears the takeoff from where the aircraft is. Empty
	// is a full-length departure, and nothing is said about an intersection.
	Intersection string `json:"intersection,omitempty"`
	// SameFrequency says Tower is on this position's own channel: one
	// controller working both, so the pilot hears no transfer and Tower does
	// not greet them as a new call.
	SameFrequency bool `json:"sameFrequency,omitempty"`
	// Ready says the pilot is at the hold line and asking for the runway now:
	// on a shared channel Tower answers it as the one controller would, rather
	// than waiting for the pilot to say it again.
	Ready bool `json:"ready,omitempty"`
}

// Dependencies are the ports Ground holds. Both are optional at construction so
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
	// Surfaces is the airport diagram. Without it Ground can talk to a pilot
	// but cannot taxi them anywhere.
	Surfaces contract.Surfaces
	// Airports is the field as published, read for the country it is in:
	// whose air traffic order Ground says its words to
	// (docs/national-standards.md). Without it Ground keeps the wording it
	// always used.
	Airports contract.Airports
	// Stations is the published position directory, so a handoff can name the
	// channel the field publishes for Tower instead of only naming Tower.
	Stations contract.Stations

	// Sectors is which of this field's positions for a role works an aircraft
	// where it is, at a field that publishes several. It is optional: without
	// it this position names the channel it always named.
	Sectors contract.Sectors
	// Field is how the field is being run. A pilot who asks to taxi for
	// departure without naming a runway is asking for the one in use, and this
	// is where that answer comes from.
	Field contract.Configuration
	// Airspace answers who owns the sky at a point, and Ground needs it for one
	// thing: a field that publishes its tower from several positions on several
	// frequencies has not told anybody which one this aircraft belongs to, and
	// the boundary has. It is optional, and without it a handoff names the role
	// and no number rather than picking one.
	Airspace contract.Airspace
	// Zones is shared movement authority: whether the pavement a route needs
	// has already been given to somebody else. It cannot be answered from this
	// flight's private state, because it is a question about every other
	// aircraft on the field. Without it Ground still taxis aircraft — one
	// console sees every route it issued — but two consoles cannot agree.
	Zones contract.SurfaceZones
	// Telephony is each operator's published radio name, FAA JO 7340.2's, so a
	// callsign is said the way it is said rather than the way it is written.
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
		zones: deps.Zones, airspace: deps.Airspace,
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
	return outcome.Following(moved), nil
}

// currentRecord is what this position remembers about the aircraft, and the
// event that started it again where what it remembered was about another
// airport.
//
// A record about another airport is not this one's. Landing at CYYZ off a CYOW
// departure, Ground still held Ottawa's taxi to 32 and "handed to Tower" for
// this aircraft. A flight keeps one ID for its whole journey, so the record now
// says which field it is about, and an aircraft on this position's frequency at
// another field starts from nothing. Only on the frequency: position reports
// are filed under whichever airport is nearest, and passing one is not working
// it.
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

// field is the airport this station works, indexed for one turn.
//
// The second return is why there is no diagram, which becomes a Ground event
// rather than a log line: a controller that cannot see the field has to leave a
// record of it, because everything it declines to do afterwards follows from it.
func (m *Module) field(ctx context.Context, input contract.Input) (*diagram, string) {
	surface, issue := contract.SurfaceOf(ctx, m.surfaces, input.Station)
	if issue != "" {
		return nil, issue
	}
	return newDiagram(surface), ""
}

// channelFor is what a role transmits on at this field, when the field
// publishes exactly one of them.
//
// Several published positions is not an error and not a reason to pick one:
// Toronto works three Ground positions, and which one an aircraft belongs to is
// a facility decision this controller does not hold. Then the role is named
// without a number, which a pilot with the chart can act on.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) contract.FrequencyHz {
	if m.stations == nil || input.Station.Facility == "" {
		return 0
	}
	// The field's own answer first, where it publishes several positions for
	// this role and its names say which part of the aerodrome each one works.
	// A pilot sent to the sector that has them is the only answer that is both
	// a real frequency and the right one; everything below is what to say when
	// nothing published distinguishes them.
	if station, found := contract.WorkingPosition(ctx, m.sectors, input.Station.Facility, role, input.World.Ownship); found {
		return station.FrequencyHz
	}
	// Distinct channels, not distinct positions. A field that publishes one
	// role from several positions has not necessarily published several
	// frequencies for it, and where they all name the same one there is nothing
	// ambiguous to protect a pilot from — the aircraft is sent to a number the
	// field itself agrees on.
	//
	// This is why an aircraft at CYOW was told "contact Tower" and left to find
	// the frequency: the field publishes the tower more than once, every entry
	// says 118.8, and counting the entries rather than the numbers made one
	// answer look like several.
	//
	// Genuinely different frequencies still get the role and no number. Picking
	// one of those would be choosing which controller a pilot talks to, which
	// is a facility's decision and not this one's.
	var channel contract.FrequencyHz
	for _, station := range contract.PositionsFor(ctx, m.stations, input.Station.Facility, role) {
		if channel != 0 && station.FrequencyHz != channel {
			// Several frequencies for one role, and the field's own names did
			// not settle it above. The published boundary is asked next:
			// whoever owns the sky the aeroplane is sitting in is the position
			// it is being sent to.
			//
			// This is the same question the radar positions already ask, and it
			// is why a departure could name Tower's frequency while Ground,
			// reading the whole list, could not.
			if owner := m.owningChannel(ctx, input, role); owner != 0 {
				return owner
			}
			// And with nothing left to choose with, the first published rather
			// than no number at all. Every frequency a field publishes for a
			// role reaches that role here, because routing assigns a transcript
			// by the one the pilot keyed up on — so the pilot cannot be sent to
			// a position that will not answer, and the only pilot who cannot
			// act on this is the one sent to a role with no number.
			return channel
		}
		channel = station.FrequencyHz
	}
	return channel
}

// offeredTower is the channel of the Tower position this aircraft was offered
// to, which is the one the pilot is sent to and sent to again. Asked afresh,
// the field may answer with another position, which was told nothing.
func (m *Module) offeredTower(ctx context.Context, state State, input contract.Input) contract.FrequencyHz {
	if state.TowerChannel != 0 {
		return state.TowerChannel
	}
	return m.channelFor(ctx, input, contract.RoleTower)
}

// owningChannel is the frequency of the position that owns the sky where this
// aircraft is, when it is the role being looked for.
//
// It answers nothing rather than guessing: a boundary that names a different
// role than the one being handed to is not about this handoff, and a console
// with no airspace data has no basis to choose between published frequencies.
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

// inUse is the runway the field is working, or nothing when the console cannot
// say.
//
// Ground does not choose it and has no opinion about it: the airport's own
// published flows and its own reported weather decide it, which is the whole
// difference between taxiing an aircraft to the runway the field is using and
// taxiing it to one this controller picked.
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

// say builds a Ground transmission. Readback is decided by category through
// Ground's own table, so nothing can transmit a clearance that nobody has to
// repeat back.
func say(input contract.Input, category contract.TransmissionCategory, words contract.Words) *contract.Transmission {
	return contract.SayIn(contract.RoleGround, spokenFor(input), category, words, requiresReadback(category))
}

// recorder accumulates one turn's events and coordination so a policy branch
// can record a decision where it is made, instead of threading encoding errors
// back through every return.
type recorder struct{ contract.Recorder }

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

// speak finishes the turn with something said on the radio.
//
// The words are said twice: in English, which is the transmission's Text and
// what every check reads, and in the pilot's language where this position
// speaks it, which is what they hear.
func (r *recorder) speak(input contract.Input, category contract.TransmissionCategory, words contract.Words, timers ...contract.TimerChange) (contract.Outcome, error) {
	transmission := say(input, category, words)
	return r.Transmit(transmission, timers...)
}

// instruct is speak for words that instruct, with the elements they said
// (contract/uplink.go), built from the same values as the words.
func (r *recorder) instruct(input contract.Input, category contract.TransmissionCategory, words contract.Words, elements []contract.Element, timers ...contract.TimerChange) (contract.Outcome, error) {
	return r.Transmit(contract.Instructing(say(input, category, words), elements...), timers...)
}

// noDiagram records why Ground cannot see the field and stands the pilot by.
// A route invented without a diagram is a route onto a runway.
func (r *recorder) noDiagram(input contract.Input, reason string) (contract.Outcome, error) {
	r.Add(eventSurfaceUnavailable, surfaceUnavailable{Airport: input.Station.Facility, Reason: reason})
	return r.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
}

// readbackTimer is when Ground will ask again for a readback it has not had.
//
// The deadline is measured from when the pilot could have finished hearing the
// words, which is neither when the turn arrived nor when the decision was
// taken. Those are the same instant to a console and minutes apart to a pilot:
// the turn is stamped when the aircraft keyed up, the language model then takes
// as long as it takes — thirteen seconds, on the flight that produced this
// comment — and the transmission still has to reach the aeroplane and be read
// out loud. A twenty-second window opened at the turn was over before the pilot
// had heard the instruction, so Ground asked for a readback of something it was
// still in the middle of saying, twice.
//
// spoken is the transmission's own text, and may be empty where the caller does
// not have it; the allowance is then just the window.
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
