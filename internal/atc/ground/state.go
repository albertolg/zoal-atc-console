package ground

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Ground's private vocabulary. Every one of these is namespaced to this role
// because no other controller may decode this state, and the runtime refuses an
// outcome carrying somebody else's event.
const (
	eventContactEstablished    = "ground.contact_established"
	eventPilotTurnObserved     = "ground.pilot_turn_observed"
	eventTaxiRequestNoted      = "ground.taxi_request_noted"
	eventQuestionAsked         = "ground.question_asked"
	eventAcknowledged          = "ground.acknowledged"
	eventUnableReported        = "ground.unable_reported"
	eventTaxiIssued            = "ground.taxi_instruction_issued"
	eventTaxiHeldForTraffic    = "ground.taxi_held_for_traffic"
	eventTaxiFollowsTraffic    = "ground.taxi_follows_traffic"
	eventTaxiGivesWay          = "ground.taxi_gives_way"
	eventPushbackRefused       = "ground.pushback_refused"
	eventPushbackApproved      = "ground.pushback_approved"
	eventPushbackHeld          = "ground.pushback_held"
	eventPushbackWithdrawn     = "ground.pushback_withdrawn"
	eventClearanceReferred     = "ground.clearance_referred"
	eventTransmissionConfirmed = "ground.transmission_confirmed"
	eventTaxiWithdrawn         = "ground.taxi_instruction_withdrawn"
	eventTaxiCompleted         = "ground.taxi_completed"
	eventReadbackRejected      = "ground.readback_rejected"
	eventReadbackOverdue       = "ground.readback_overdue"
	eventHoldShortAcknowledged = "ground.hold_short_acknowledged"
	eventTaxiResumed           = "ground.taxi_resumed"
	eventIncursionObserved     = "ground.runway_incursion_observed"
	eventIncursionCleared      = "ground.runway_incursion_cleared"
	eventSurfaceUnavailable    = "ground.surface_unavailable"
	eventProgressiveStarted    = "ground.progressive_taxi_started"
	eventProgressiveAdvanced   = "ground.progressive_step_issued"
	eventHandedToTower         = "ground.handed_to_tower"
	eventHandoffOffered        = "ground.handoff_offered"
	eventHandoffRefused        = "ground.handoff_refused"
	eventHandoffWithdrawn      = "ground.handoff_withdrawn"
	eventCoordinationSeen      = "ground.coordination_received"
	eventDeliveryRecorded      = "ground.delivery_recorded"
	eventEmergencyDeclared     = "ground.emergency_declared"
	eventIdentityUnsettled     = "ground.identity_unsettled"
	eventFlightSessionEnded    = "ground.flight_session_ended"
	eventStandHeld             = "ground.stand_held"
	eventFacilityWorked        = "ground.facility_worked"
	eventTurnUnplaced          = "ground.turn_unplaced"
	eventQuestionAnswered      = "ground.question_answered"
	eventQuestionElsewhere     = "ground.question_elsewhere"
	eventQuestionUnanswered    = "ground.question_unanswered"
	eventQuestionRetired       = "ground.question_retired"
	eventQuestionDeferred      = "ground.question_deferred"
	eventQuestionPrepared      = "ground.question_prepared"
	eventSpacingHeld           = "ground.taxi_spacing_held"
	eventSpacingResumed        = "ground.taxi_spacing_resumed"
	eventHoldReadBack          = "ground.hold_read_back"
	eventTaxiRouteRenewed      = "ground.taxi_route_renewed"
	eventTaxiRerouted          = "ground.taxi_rerouted"
)

// TaxiInstruction is what Ground told one aircraft to do on the surface, and
// how sure it is that the aircraft actually received it.
//
// Heard and ReadBack are separate on purpose. Heard is the aircraft's own
// delivery report, or a readback arriving as proof. ReadBack is the pilot
// saying the instruction back correctly. A console that conflates the two comes
// to believe it issued instructions nobody was ever given.
type TaxiInstruction struct {
	ID string `json:"id"`
	// IssuedAtTurn is how many transmissions the aircraft had made when this
	// was issued. A turn at or below it was spoken before the pilot could have
	// heard this, so it cannot be a readback of it.
	IssuedAtTurn uint64 `json:"issuedAtTurn,omitempty"`
	// Unspoken is an instruction this position holds and has not said: a taxi
	// resumed after a crossing while the pilot was still on Tower's frequency.
	// The pilot's next call is answered with it.
	Unspoken bool `json:"unspoken,omitempty"`
	// Crossed is the runway Tower put the aircraft across while the
	// continuation was held unspoken: what the pilot checks in having done.
	Crossed           string   `json:"crossed,omitempty"`
	Destination       string   `json:"destination"`
	DestinationNode   string   `json:"destinationNode"`
	DestinationRunway bool     `json:"destinationRunway,omitempty"`
	Inbound           bool     `json:"inbound,omitempty"`
	Route             []string `json:"route,omitempty"`
	// AlongRunways are the entries of Route that are runway pavement, named
	// by the end the aircraft taxis toward, and said as runways.
	AlongRunways []string `json:"alongRunways,omitempty"`
	Path         []string `json:"path,omitempty"`
	HoldShort    string   `json:"holdShort,omitempty"`
	// Flow is the runway end the aircraft's traffic is moving toward: the
	// runway it was sent to, or the one the field was using when it was sent
	// somewhere else. Every runway the route meets is named by the end
	// pointing that way.
	Flow string `json:"flow,omitempty"`
	// Intersection is the taxiway of an intersection departure the pilot asked
	// for. Empty is a full-length departure.
	Intersection string `json:"intersection,omitempty"`
	// FieldRunway is the runway the field was departing when this was
	// issued. A taxi to it is a taxi to the runway in use, and when the field
	// turns round Ground sends the aircraft to the new one (#1225); a runway
	// the pilot asked for that was not it is theirs and stays.
	FieldRunway string `json:"fieldRunway,omitempty"`
	// Text is exactly what went out, so a correction or a repeat is the same
	// instruction rather than a second one built from state that has moved.
	contract.Phrase
	Heard     bool  `json:"heard,omitempty"`
	ReadBack  bool  `json:"readBack,omitempty"`
	Holding   bool  `json:"holding,omitempty"`
	Reminders uint8 `json:"reminders,omitempty"`
	// Taxi is the instruction as an element (contract/uplink.go), with the
	// path resolved to points when it was issued, so a repeat or a resumed
	// taxi carries it without the diagram.
	Taxi *contract.Element `json:"taxi,omitempty"`
	// Reserved is when the pavement this route holds was last taken or
	// renewed. A route is held while its aircraft is on it, however long
	// that takes, and Ground renews it from here (renewRoute).
	Reserved time.Time `json:"reserved"`
}

// taxiElement is a taxi instruction as an element: where to, the way, the
// taxiways said and the runway to stop before.
func taxiElement(field *diagram, i TaxiInstruction, holdShort string) contract.Element {
	e := contract.Element{Kind: contract.ElementTaxi, Taxiways: i.Route}
	if i.DestinationRunway {
		e.Runway = i.Destination
		if strings.Contains(e.Runway, "/") && i.Flow != "" {
			e.Runway = i.Flow
		}
	} else {
		e.Fix = i.Destination
	}
	if holdShort != "" {
		e.HoldShort = []string{holdShort}
	}
	for _, id := range i.Path {
		if node, found := field.nodes[id]; found {
			e.Route = append(e.Route, geo.At(node.LatitudeDeg, node.LongitudeDeg))
		}
	}
	return e
}

// taxiElements is the instruction's element with the hold short it now
// carries, or none for an instruction from before elements were kept.
func (i *TaxiInstruction) taxiElements(holdShort string) []contract.Element {
	if i.Taxi == nil {
		return nil
	}
	e := *i.Taxi
	e.HoldShort = nil
	if holdShort != "" {
		e.HoldShort = []string{holdShort}
	}
	return []contract.Element{e}
}

// TaxiConversation is pilot-supplied context for an unfinished taxi exchange.
// It is not an instruction and carries no route or authority. Requested is
// false when Ground only remembers a position from the opening call; a bare
// answer can continue the exchange only after a taxi request made it true.
type TaxiConversation struct {
	Destination string    `json:"destination,omitempty"`
	Origin      string    `json:"origin,omitempty"`
	Requested   bool      `json:"requested,omitempty"`
	Needed      string    `json:"needed,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// DeferredAct preserves the grounded evidence behind the one act Ground works
// first. It is deliberately inert: retained slots never execute themselves.
type DeferredAct struct {
	Intent string            `json:"intent"`
	Slots  map[string]string `json:"slots,omitempty"`
}

// State is private to Ground. No other controller may import or decode it.
type State struct {
	SchemaVersion uint16 `json:"schemaVersion"`
	// Facility is the airport this record is about. A flight keeps one ID for
	// the whole journey, so this position at the field it left and at the
	// field it lands at share this record unless it says which it belongs to.
	Facility           string `json:"facility,omitempty"`
	ContactEstablished bool   `json:"contactEstablished"`
	PilotTurns         uint64 `json:"pilotTurns"`
	// PassedTurn is the last of the pilot's transmissions another seat on this
	// channel gave to Ground to answer (passed_call.go).
	PassedTurn       uint64        `json:"passedTurn,omitempty"`
	LastIntent       string        `json:"lastIntent,omitempty"`
	AlsoHeard        []string      `json:"alsoHeard,omitempty"`
	DeferredActs     []DeferredAct `json:"deferredActs,omitempty"`
	Emergency        bool          `json:"emergency,omitempty"`
	EmergencyKind    string        `json:"emergencyKind,omitempty"`
	EmergencyProblem string        `json:"emergencyProblem,omitempty"`

	Taxi *TaxiInstruction `json:"taxi,omitempty"`
	// Pushback is the push approved off the stand, or held for traffic, until
	// the taxi that follows it.
	Pushback *PushbackApproval `json:"pushback,omitempty"`
	// Unheard is where the last taxi instruction sent the aircraft, when it
	// never played in the cockpit and was withdrawn with its pavement. The
	// pilot's "say again" is a request for it, decided again rather than
	// recited (G-3, docs/architecture/exploration.md).
	Unheard *UnheardTaxi `json:"unheard,omitempty"`
	// Stand is the gate held for this aircraft in the shared stand authority,
	// so a change of gate gives the old one back.
	Stand string `json:"stand,omitempty"`
	// Parked is an aircraft that taxied in to the stand it was sent to.
	// Ground expects nothing more of it: a pilot who has just parked calls
	// when they want to go, and offering the pushback as the call expected
	// sent RPA3569 from Ottawa's Gate 28 two minutes after it arrived (#1293).
	// The next push or taxi ends it.
	Parked           bool              `json:"parked,omitempty"`
	TaxiConversation *TaxiConversation `json:"taxiConversation,omitempty"`

	Progressive     bool   `json:"progressive,omitempty"`
	ProgressiveStep int    `json:"progressiveStep,omitempty"`
	AlertedRunway   string `json:"alertedRunway,omitempty"`
	HandedToTower   bool   `json:"handedToTower,omitempty"`
	// SpacingHeld is the aircraft this one was stopped behind on the taxiway,
	// until there is room to continue.
	SpacingHeld string `json:"spacingHeld,omitempty"`
	// SpacingHeldAt is when it was stopped there. A hold behind an aircraft
	// that never moves is one Ground ends itself, by routing round it
	// (breakHeadOn), and this is how long it has waited. Zero, in a state
	// from before it was kept, is a hold of unknown age, and old enough.
	SpacingHeldAt time.Time `json:"spacingHeldAt"`
	// RampHeld is the aircraft an arrival was stopped short of the stand for:
	// a departure coming out of the lane it is going into, or standing on
	// the stand it was sent to (watchRamp). RampHeldAt is since when.
	RampHeld   string    `json:"rampHeld,omitempty"`
	RampHeldAt time.Time `json:"rampHeldAt"`
	// HeardCallsign is the callsign the pilot calls themselves, kept only
	// while the flight reports none, so this position still addresses them
	// (G71).
	HeardCallsign string `json:"heardCallsign,omitempty"`
	// OfferedToTower is the runway Ground has asked Tower to take this aircraft
	// for, and has not yet been answered about. A transfer is coordinated and
	// then spoken, so between the two there is a moment where the aircraft
	// belongs to neither, and this is it.
	OfferedToTower string `json:"offeredToTower,omitempty"`
	// OfferedPurpose is why, carried from the offer to the transfer because
	// only one of them expects the aeroplane back and the acceptance does not
	// say which it is answering.
	OfferedPurpose string `json:"offeredPurpose,omitempty"`
	// TowerChannel is the channel of the Tower position the last offer was
	// made to, and the one the pilot is sent to: the position that agreed to
	// take the aircraft is the only one that knows why it is coming. Zero
	// where the offer found no channel, and on state from before it was kept.
	TowerChannel contract.FrequencyHz `json:"towerChannel,omitempty"`

	// AwayAtTower is the runway this aircraft was lent to Tower to cross, and
	// it is empty whenever the aeroplane is Ground's.
	//
	// A departure handoff is a transfer and ends this position's interest. A
	// crossing is a loan: the taxi is unfinished, the aircraft comes back on
	// the far side, and Ground has to be expecting it — otherwise Tower's
	// hand-back is a coordination about an aircraft this controller believes it
	// already gave away, and the taxi stops in the middle of the airport.
	AwayAtTower string `json:"awayAtTower,omitempty"`

	// HeldForTraffic is the pavement the last taxi request was stopped by, kept
	// so a controller repeating itself says the same thing, an operator can see
	// why an aircraft is not moving, and the pilot's readback of the hold has
	// something to be checked against. A taxi instruction ends it.
	HeldForTraffic string `json:"heldForTraffic,omitempty"`
	// Held is that hold standing, whether or not the pavement has a name.
	// HeldForTraffic alone was both, and a route refused for a conflict on an
	// unnamed connector held the aircraft with nothing written down: Ground
	// stopped resuming it and offered the taxi call again, and out of Toronto
	// ROU1958 asked and was told "hold position, traffic" for nine minutes.
	Held bool `json:"held,omitempty"`
	// HoldReadBack is the "hold position" standing now — for traffic before a
	// taxi, or behind traffic on the way — read back. Without it the readback
	// stayed on the menu after it was accepted, every press published a newer
	// menu, and out of Toronto JZA838 said "holding position, traffic" every
	// five seconds for as long as it was held. A hold said again owes it again.
	HoldReadBack bool `json:"holdReadBack,omitempty"`

	// Asking is the transmission this controller heard, could not place, and
	// stood the pilot by about. The words are kept because the activation that
	// answers them is not the one that heard them: answering reasons, and that
	// takes tens of seconds.
	Asking *answer.Question `json:"asking,omitempty"`

	// RouteWatch is the aircraft against the route it was given, and Correction
	// the last time it was told it is off it, until that is heard (G92).
	RouteWatch RouteWatch       `json:"routeWatch,omitzero"`
	Correction *RouteCorrection `json:"correction,omitempty"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
	LastSurfaceIssue    string `json:"lastSurfaceIssue,omitempty"`
}

func initialState() State { return State{SchemaVersion: stateSchema} }

func encodeState(state State) json.RawMessage {
	return contract.EncodeState(contract.RoleGround, state)
}

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleGround, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

// openTaxiConversation returns a copy only while the exchange is fresh.
// Expiry is checked at use time so a stale fragment cannot attach to a new
// request even if no timer fired while the frequency was quiet.
//
// A request held for traffic is the exception: it stays open until the taxi
// goes out. "Hold position, traffic" is a promise that the taxi follows, and
// the window is for a request the pilot has not finished, not one Ground has
// not finished answering. Into Toronto on 2 December ROU1642 and UAL2603
// were held for traffic, the window closed five minutes later with both still
// holding, and from then on every report was "held request expired": neither
// was ever sent, and the departures told to follow them sat behind them for
// most of an hour.
func (s *State) openTaxiConversation(at time.Time) *TaxiConversation {
	if s.TaxiConversation == nil {
		return nil
	}
	held := s.heldForTraffic() && s.TaxiConversation.Requested
	if !held && at.Sub(s.TaxiConversation.UpdatedAt) > requestWindow {
		return nil
	}
	conversation := *s.TaxiConversation
	return &conversation
}

type contactEstablished struct {
	Callsign string `json:"callsign"`
}
type pilotTurnObserved struct {
	Intent string `json:"intent"`
	// Callsign is what the pilot called themselves, recorded only when the
	// flight reports no callsign of its own.
	Callsign       string        `json:"callsign,omitempty"`
	JudgementIssue string        `json:"judgementIssue,omitempty"`
	Also           []string      `json:"also,omitempty"`
	Deferred       []DeferredAct `json:"deferred,omitempty"`
}
type taxiRequestNoted struct {
	Conversation TaxiConversation `json:"conversation"`
}
type questionAsked struct {
	Element  string `json:"element,omitempty"`
	Answered bool   `json:"answered"`
}
type acknowledged struct{}
type unableReported struct {
	Element       string `json:"element,omitempty"`
	InstructionID string `json:"instructionId,omitempty"`
}
type emergencyDeclared struct {
	Distress bool   `json:"distress"`
	Problem  string `json:"problem,omitempty"`
}
type identityUnsettled struct {
	Claimed string `json:"claimed,omitempty"`
	Known   string `json:"known,omitempty"`
	Intent  string `json:"intent"`
}
type taxiIssued struct {
	Instruction TaxiInstruction `json:"instruction"`
}

// pushbackRefused is a push asked for and not given: before #1068 every one,
// as the ramp's business; now one from somewhere that is not a stand to push
// off, or a stand the aircraft taxis out of forward.
type pushbackRefused struct {
	Reason string `json:"reason"`
}

// pushbackApproved is a push approved, with the pavement it holds.
type pushbackApproved struct {
	Approval PushbackApproval `json:"approval"`
}

// pushbackHeld is a push asked for and held for traffic, approved unasked
// when the pavement clears. Why is what held it: traffic on the pavement,
// moving near the junction, or pavement reserved for somebody else.
type pushbackHeld struct {
	Approval PushbackApproval `json:"approval"`
	Why      string           `json:"why,omitempty"`
}

// pushbackWithdrawn is a push that stopped standing: never heard, or asked
// for by an aircraft no longer on a stand.
type pushbackWithdrawn struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

// clearanceReferred is a pilot who asked Ground for a clearance and was sent
// to Clearance Delivery for it.
type clearanceReferred struct{}

// taxiFollowsTraffic is a taxi instruction issued behind somebody.
//
// It records what the pilot was told to look for and nothing about what happens
// next: a follow is a description, not a clearance, and this position keeps no
// authority over the aircraft in front.
type taxiFollowsTraffic struct {
	Where        string `json:"where,omitempty"`
	Traffic      string `json:"traffic,omitempty"`
	AircraftType string `json:"aircraftType,omitempty"`
}

// taxiGivesWay is a route that joins another aircraft's at an intersection
// from a different taxiway, taken after theirs: the pilot is told to give way.
type taxiGivesWay struct {
	Where        string `json:"where,omitempty"`
	Traffic      string `json:"traffic,omitempty"`
	AircraftType string `json:"aircraftType,omitempty"`
}

// taxiHeldForTraffic is a route Ground planned and did not issue, because
// something was already on it.
//
// It carries why rather than only that. "Reserved" is another aircraft this
// console has already routed over that pavement; "unidentified" and "stale" are
// surveillance saying something is there that Ground cannot name or cannot
// place any more. The pilot hears the same hold either way, and an operator
// reading the journal should not have to guess which happened.
type taxiHeldForTraffic struct {
	Where        string           `json:"where,omitempty"`
	Why          string           `json:"why"`
	Traffic      string           `json:"traffic,omitempty"`
	Conversation TaxiConversation `json:"conversation"`
	// Supersedes is the instruction "hold position" replaced, where the
	// aircraft was following one when it asked for another.
	Supersedes string `json:"supersedes,omitempty"`
}

// transmissionConfirmed is the aircraft demonstrably receiving something Ground
// said, either by its own delivery report or by reading it back.
type transmissionConfirmed struct {
	ID       string `json:"id"`
	ReadBack bool   `json:"readBack,omitempty"`
}
type taxiWithdrawn struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// UnheardTaxi is a taxi the pilot never heard.
type UnheardTaxi struct {
	Destination       string `json:"destination"`
	DestinationRunway bool   `json:"destinationRunway,omitempty"`
}

// taxiCompleted is a taxi to somewhere other than a runway that the aircraft
// has finished: it is stopped where it was sent.
type taxiCompleted struct {
	ID          string `json:"id"`
	Destination string `json:"destination"`
}
type readbackRejected struct {
	ID       string `json:"id"`
	Element  string `json:"element,omitempty"`
	Expected string `json:"expected,omitempty"`
	Heard    string `json:"heard,omitempty"`
}
type readbackOverdue struct {
	ID string `json:"id"`
}
type holdShortAcknowledged struct {
	Runway string `json:"runway"`
}

// taxiResumed is the aircraft coming back from Tower with the runway behind it
// and the taxi unfinished.
type taxiResumed struct {
	// Crossed is the runway it has been put across, so a hand-back about a
	// different one is an answer to something this position did not ask.
	Crossed string `json:"crossed"`
	// NextHoldShort is where the rest of the route stops, which is another
	// runway at a field with two on one taxiway, and nothing at a field with
	// one.
	NextHoldShort  string `json:"nextHoldShort,omitempty"`
	Unspoken       bool   `json:"unspoken,omitempty"`
	IssuedAtTurn   uint64 `json:"issuedAtTurn,omitempty"`
	TransmissionID string `json:"transmissionId,omitempty"`
	contract.Phrase
}
type incursionObserved struct {
	Runway string `json:"runway"`
}
type incursionCleared struct {
	Runway string `json:"runway"`
}
type surfaceUnavailable struct {
	Airport string `json:"airport,omitempty"`
	Reason  string `json:"reason"`
}
type progressiveStarted struct {
	Step int `json:"step"`
}
type progressiveAdvanced struct {
	Step int `json:"step"`
}

// handoffOffered is Ground asking Tower to take the aircraft. It is not the
// handoff: the pilot has not been told anything yet.
type handoffOffered struct {
	Runway string `json:"runway"`
	// Purpose says whether the aeroplane is being transferred or lent.
	Purpose string `json:"purpose,omitempty"`
	// Channel is the channel of the position it is offered to.
	Channel contract.FrequencyHz `json:"channel,omitempty"`
}

// handoffWithdrawn is this position taking back an offer Tower has not
// answered. Nobody refused it; the reason to make it stopped being true.
type handoffWithdrawn struct {
	Runway string `json:"runway"`
	Reason string `json:"reason,omitempty"`
}

type handoffRefused struct {
	Runway string `json:"runway"`
	Reason string `json:"reason,omitempty"`
}

type handedToTower struct {
	Runway  string `json:"runway,omitempty"`
	Purpose string `json:"purpose,omitempty"`
}
type coordinationSeen struct {
	Kind string `json:"kind"`
}

// flightSessionEnded carries nothing. Which session ended is the input's own
// business and Ground keeps no history of them; the event exists so the reset
// is a recorded decision in the journal rather than an invisible one.
type flightSessionEnded struct{}

type deliveryRecorded = contract.DeliveryRecorded

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	switch event.Kind {
	case eventFacilityWorked:
		payload, err := contract.DecodeEvent[facilityWorked](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Facility != "" && s.Facility != payload.Facility {
			// Another airport's position. Everything remembered was about the
			// field the aircraft left.
			*s = State{SchemaVersion: s.SchemaVersion}
		}
		s.Facility = payload.Facility

	case eventStandHeld:
		payload, err := contract.DecodeEvent[standHeld](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if payload.Issue == "" {
			s.Stand = payload.Stand
		}

	case eventFlightSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleGround, event); err != nil {
			return err
		}
		// A new session in the same airframe is a different journey, and none
		// of what Ground knew about the last one is true of it. Everything
		// goes rather than a chosen few fields, because the failure this fixes
		// was one field nobody thought to choose: a handoff completed at the
		// end of one flight left HandedToTower set, and the next flight's
		// handoff was answered "the aircraft has already gone" every time
		// Tower accepted it. The pilot reported holding short twice, Tower
		// agreed to take them twice, and nobody ever said "contact Tower".
		//
		// A reset that names the fields it clears would have missed that one
		// exactly as the original code did, so this names none of them.
		*s = State{SchemaVersion: s.SchemaVersion}

	case eventContactEstablished:
		if _, err := contract.DecodeEvent[contactEstablished](contract.RoleGround, event); err != nil {
			return err
		}
		s.ContactEstablished = true

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		if payload.Callsign != "" {
			s.HeardCallsign = payload.Callsign
		}
		s.AlsoHeard = payload.Also
		s.DeferredActs = payload.Deferred

	case eventCallPassed:
		payload, err := contract.DecodeEvent[callPassed](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.PassedTurn = max(s.PassedTurn, payload.Turn)

	case eventTaxiRequestNoted:
		payload, err := contract.DecodeEvent[taxiRequestNoted](contract.RoleGround, event)
		if err != nil {
			return err
		}
		conversation := payload.Conversation
		s.TaxiConversation = &conversation

	case eventPushbackRefused:
		if _, err := contract.DecodeEvent[pushbackRefused](contract.RoleGround, event); err != nil {
			return err
		}

	case eventPushbackApproved:
		payload, err := contract.DecodeEvent[pushbackApproved](contract.RoleGround, event)
		if err != nil {
			return err
		}
		approval := payload.Approval
		s.Pushback = &approval
		s.Parked = false

	case eventPushbackHeld:
		payload, err := contract.DecodeEvent[pushbackHeld](contract.RoleGround, event)
		if err != nil {
			return err
		}
		approval := payload.Approval
		s.Pushback = &approval
		s.Parked = false

	case eventPushbackWithdrawn:
		payload, err := contract.DecodeEvent[pushbackWithdrawn](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Pushback != nil && s.Pushback.ID == payload.ID {
			s.Pushback = nil
		}

	case eventClearanceReferred:
		if _, err := contract.DecodeEvent[clearanceReferred](contract.RoleGround, event); err != nil {
			return err
		}

	case eventTaxiFollowsTraffic:
		if _, err := contract.DecodeEvent[taxiFollowsTraffic](contract.RoleGround, event); err != nil {
			return err
		}

	case eventTaxiGivesWay:
		if _, err := contract.DecodeEvent[taxiGivesWay](contract.RoleGround, event); err != nil {
			return err
		}

	case eventTaxiHeldForTraffic:
		payload, err := contract.DecodeEvent[taxiHeldForTraffic](contract.RoleGround, event)
		if err != nil {
			return err
		}
		// The request stays open. A pilot held for traffic has not been
		// answered, and the destination they already gave must still be there
		// when the taxiway clears rather than having to be asked for again.
		conversation := payload.Conversation
		s.TaxiConversation = &conversation
		s.HeldForTraffic, s.Held = payload.Where, true
		s.HoldReadBack = false
		if payload.Supersedes != "" && s.Taxi != nil && s.Taxi.ID == payload.Supersedes {
			s.Taxi = nil
			s.Parked = false
			s.Progressive = false
			s.ProgressiveStep = 0
		}

	case eventQuestionAsked:
		if _, err := contract.DecodeEvent[questionAsked](contract.RoleGround, event); err != nil {
			return err
		}

	case eventAcknowledged:
		if _, err := contract.DecodeEvent[acknowledged](contract.RoleGround, event); err != nil {
			return err
		}

	case eventUnableReported:
		if _, err := contract.DecodeEvent[unableReported](contract.RoleGround, event); err != nil {
			return err
		}

	case eventEmergencyDeclared:
		payload, err := contract.DecodeEvent[emergencyDeclared](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.Emergency = true
		s.EmergencyKind = "urgency"
		if payload.Distress {
			s.EmergencyKind = "distress"
		}
		s.EmergencyProblem = payload.Problem

	case eventIdentityUnsettled:
		if _, err := contract.DecodeEvent[identityUnsettled](contract.RoleGround, event); err != nil {
			return err
		}

	case eventTaxiIssued:
		payload, err := contract.DecodeEvent[taxiIssued](contract.RoleGround, event)
		if err != nil {
			return err
		}
		instruction := payload.Instruction
		s.Taxi = &instruction
		s.Parked = false
		s.Unheard = nil
		// The push is over: this is the taxi it was for.
		s.Pushback = nil
		s.TaxiConversation = nil
		// The hold is over: this is what it was holding the aircraft for.
		s.HeldForTraffic, s.Held = "", false
		// And any hold on the way: a new route is the instruction to taxi.
		s.SpacingHeld, s.SpacingHeldAt = "", time.Time{}
		s.RampHeld, s.RampHeldAt = "", time.Time{}
		s.HoldReadBack = false
		s.AlertedRunway = ""
		s.ProgressiveStep = 0
		// Issuing a taxi is this position taking the aircraft, so everything
		// about having given it away stops being true.
		//
		// HandedToTower is the one that matters and it used to survive here.
		// It means "transferred for departure, Ground is finished", and
		// nothing cleared it — so an aeroplane that departed and was taxied
		// again, for any reason, carried it for the rest of the session and
		// every later crossing offer was refused by handoffAccepted. A live
		// flight sat at a hold line because of it.
		s.HandedToTower = false
		s.AwayAtTower = ""
		s.OfferedToTower = ""
		s.OfferedPurpose = ""
		// A new route is watched from the beginning.
		s.RouteWatch, s.Correction = RouteWatch{}, nil

	case eventRouteWatched:
		payload, err := contract.DecodeEvent[routeWatched](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.RouteWatch = payload.Watch

	case eventRouteCorrected:
		payload, err := contract.DecodeEvent[routeCorrected](contract.RoleGround, event)
		if err != nil {
			return err
		}
		correction := payload.RouteCorrection
		s.Correction = &correction
		s.RouteWatch.TurningRound = payload.TurningRound
		if payload.Unable {
			// The instruction stands for want of another, and the pilot has been
			// told both. Nothing more is said about it until they are back on it.
			s.RouteWatch.Told = true
			s.RouteWatch.Runway, s.RouteWatch.AlertID, s.RouteWatch.Repeated = "", "", false
		}

	case eventPathAdopted:
		payload, err := contract.DecodeEvent[pathAdopted](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil && s.Taxi.ID == payload.ID {
			s.Taxi.Path = payload.Path
			s.Taxi.Reserved = payload.Reserved
			if payload.Taxi != nil {
				s.Taxi.Taxi = payload.Taxi
			}
			s.RouteWatch = RouteWatch{}
			s.ProgressiveStep = 0
		}

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Correction != nil && s.Correction.ID == payload.ID {
			s.Correction = nil
		}
		if s.Taxi != nil && s.Taxi.ID == payload.ID {
			s.Taxi.Heard = true
			s.Taxi.Reminders = 0
			if payload.ReadBack {
				s.Taxi.ReadBack = true
			}
		}

	case eventTaxiWithdrawn:
		payload, err := contract.DecodeEvent[taxiWithdrawn](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Correction != nil && s.Correction.ID == payload.ID {
			// The pilot still has the instruction the correction replaced, and is
			// still off it. Its pavement went back, so it is due to be taken again.
			replaced := s.Correction.Replaced
			replaced.Reserved = time.Time{}
			s.Taxi = &replaced
			s.RouteWatch = RouteWatch{Joined: true, OwedSince: s.Correction.Since}
			s.Correction = nil
			s.TaxiConversation = nil
			s.HeldForTraffic, s.Held, s.HoldReadBack = "", false, false
			break
		}
		if s.Taxi != nil && s.Taxi.ID == payload.ID {
			// The pilot never heard it, so it was never issued. Anything Ground
			// believed followed from it goes with it.
			s.Unheard = &UnheardTaxi{Destination: s.Taxi.Destination, DestinationRunway: s.Taxi.DestinationRunway}
			s.Taxi = nil
			s.AwayAtTower = ""
			s.AlertedRunway = ""
			s.Progressive = false
			s.ProgressiveStep = 0
		}

	case eventTaxiCompleted:
		payload, err := contract.DecodeEvent[taxiCompleted](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil && s.Taxi.ID == payload.ID {
			// Done: there is no instruction in force, and the next call is a
			// new request. The stand stays held; the aircraft is on it.
			s.Parked = !s.Taxi.DestinationRunway
			s.Taxi = nil
			s.Progressive = false
			s.ProgressiveStep = 0
		}

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleGround, event); err != nil {
			return err
		}

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil && s.Taxi.ID == payload.ID {
			s.Taxi.Reminders++
		}

	case eventHoldShortAcknowledged:
		payload, err := contract.DecodeEvent[holdShortAcknowledged](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil && contract.NormalizeRunway(s.Taxi.HoldShort) == contract.NormalizeRunway(payload.Runway) {
			s.Taxi.Holding = true
		}

	case eventIncursionObserved:
		payload, err := contract.DecodeEvent[incursionObserved](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.AlertedRunway = payload.Runway

	case eventIncursionCleared:
		if _, err := contract.DecodeEvent[incursionCleared](contract.RoleGround, event); err != nil {
			return err
		}
		s.AlertedRunway = ""

	case eventSurfaceUnavailable:
		payload, err := contract.DecodeEvent[surfaceUnavailable](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.LastSurfaceIssue = payload.Reason

	case eventProgressiveStarted:
		payload, err := contract.DecodeEvent[progressiveStarted](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.Progressive = true
		s.ProgressiveStep = payload.Step

	case eventSpacingHeld:
		payload, err := contract.DecodeEvent[spacingHeld](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.SpacingHeld = payload.TrackID
		s.SpacingHeldAt = payload.At
		s.RampHeld, s.RampHeldAt = "", time.Time{}
		if payload.Ramp {
			s.RampHeld, s.RampHeldAt = payload.TrackID, payload.At
		}
		s.HoldReadBack = false

	case eventTaxiRerouted:
		if _, err := contract.DecodeEvent[taxiRerouted](contract.RoleGround, event); err != nil {
			return err
		}

	case eventTaxiRouteRenewed:
		payload, err := contract.DecodeEvent[taxiRouteRenewed](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil {
			s.Taxi.Reserved = payload.At
		}

	case eventSpacingResumed:
		if _, err := contract.DecodeEvent[spacingResumed](contract.RoleGround, event); err != nil {
			return err
		}
		s.SpacingHeld = ""
		s.SpacingHeldAt = time.Time{}
		s.RampHeld, s.RampHeldAt = "", time.Time{}
		s.HoldReadBack = false

	case eventHoldReadBack:
		if _, err := contract.DecodeEvent[holdReadBack](contract.RoleGround, event); err != nil {
			return err
		}
		s.HoldReadBack = true

	case eventProgressiveAdvanced:
		payload, err := contract.DecodeEvent[progressiveAdvanced](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.ProgressiveStep = payload.Step

	case eventHandoffOffered:
		payload, err := contract.DecodeEvent[handoffOffered](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.OfferedToTower = payload.Runway
		s.OfferedPurpose = payload.Purpose
		s.TowerChannel = payload.Channel

	case eventHandoffRefused:
		if _, err := contract.DecodeEvent[handoffRefused](contract.RoleGround, event); err != nil {
			return err
		}
		s.OfferedToTower = ""
		s.OfferedPurpose = ""

	case eventHandoffWithdrawn:
		if _, err := contract.DecodeEvent[handoffWithdrawn](contract.RoleGround, event); err != nil {
			return err
		}
		s.OfferedToTower = ""
		s.OfferedPurpose = ""

	case eventHandedToTower:
		payload, err := contract.DecodeEvent[handedToTower](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if payload.Purpose == handoffForCrossing {
			// Lent, not given. The aeroplane is Tower's for as long as the
			// pavement is, and this position is expecting it back with the
			// taxi unfinished.
			s.AwayAtTower = payload.Runway
			s.OfferedToTower = ""
			s.OfferedPurpose = ""
			break
		}
		s.HandedToTower = true
		s.AwayAtTower = ""
		s.OfferedToTower = ""
		s.OfferedPurpose = ""

	case eventTaxiResumed:
		payload, err := contract.DecodeEvent[taxiResumed](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.AwayAtTower = ""
		if s.Taxi == nil {
			break
		}
		// Back from across a runway, which Tower may have put it over by another
		// taxiway than the route's.
		s.RouteWatch = RouteWatch{}
		// The instruction is the same one; what changed is where it stops and
		// that the remainder has been spoken again. It is unread until the
		// pilot reads it, because the words are new even though the clearance
		// is not.
		s.Taxi.HoldShort = payload.NextHoldShort
		s.Taxi.Holding = false
		if payload.TransmissionID != "" {
			s.Taxi.ID = payload.TransmissionID
			s.Taxi.Phrase = payload.Phrase
			s.Taxi.IssuedAtTurn = payload.IssuedAtTurn
			s.Taxi.Unspoken = payload.Unspoken
			s.Taxi.Crossed = ""
			if payload.Unspoken {
				s.Taxi.Crossed = payload.Crossed
			}
			s.Taxi.Heard = false
			s.Taxi.ReadBack = false
			s.Taxi.Reminders = 0
		}
		s.AlertedRunway = ""

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure = ""
		} else {
			s.LastDeliveryFailure = payload.Reason
		}

	default:
		return fmt.Errorf("ground: cannot reduce foreign or unknown event %q", event.Kind)
	}
	return nil
}

// spacingHeld is a taxiing aircraft stopped behind another on the taxiway.
type spacingHeld struct {
	TrackID string    `json:"trackId"`
	Meters  float64   `json:"meters"`
	At      time.Time `json:"at"`
	// Ramp is a hold short of the stand for a departure coming out of it,
	// which ends when the departure has gone rather than when there is room.
	Ramp bool `json:"ramp,omitempty"`
}

// holdReadBack is the standing "hold position" read back correctly.
type holdReadBack struct{}

// spacingResumed is the taxi continued once there was room.
type spacingResumed struct {
	Meters float64 `json:"meters,omitempty"`
}

// facilityWorked is the airport this record is about, recorded when the
// aircraft is first worked on this position's frequency there and again when
// it is on the same position's frequency at another field.
type facilityWorked = contract.FacilityWorked

// standHeld is a gate taken for this aircraft, or one that could not be
// recorded as taken because the authority did not answer.
type standHeld struct {
	Stand string `json:"stand"`
	Issue string `json:"issue,omitempty"`
}

// heldForTraffic is whether a taxi request is being held for traffic. A state
// written before Held existed says so by the pavement alone.
func (s *State) heldForTraffic() bool { return s.Held || s.HeldForTraffic != "" }

// taxiRouteRenewed is the pavement a taxi route holds taken again, so it does
// not lapse under an aircraft still on it.
type taxiRouteRenewed struct {
	At time.Time `json:"at"`
}

// taxiRerouted is a taxi planned again round an aircraft that was standing
// in the way and was not going to move: a head-on, a departure held where an
// arrival had to pass, or an arrival's stand still occupied. The new route is
// the taxiIssued beside it; this says why.
type taxiRerouted struct {
	Around []string `json:"around"`
	Why    string   `json:"why"`
}
