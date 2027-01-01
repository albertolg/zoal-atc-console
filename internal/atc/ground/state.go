package ground

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Ground's private event kinds, namespaced to this role: the runtime refuses an
// outcome carrying another role's event.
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
	eventHandoffRepeated       = "ground.handoff_repeated"
	eventHandoffSettled        = "ground.handoff_settled"
	eventHandoffDone           = "ground.handoff_done"
	eventHandoffOffered        = "ground.handoff_offered"
	eventHandoffRefused        = "ground.handoff_refused"
	eventHandoffWithdrawn      = "ground.handoff_withdrawn"
	eventCoordinationSeen      = "ground.coordination_received"
	eventDeliveryRecorded      = "ground.delivery_recorded"
	eventEmergencyDeclared     = "ground.emergency_declared"
	eventIdentityUnsettled     = "ground.identity_unsettled"
	eventFlightSessionEnded    = "ground.flight_session_ended"
	eventStandHeld             = "ground.stand_held"
	eventStandLost             = "ground.stand_lost"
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
	eventSentOnSettled         = "ground.sent_on_settled"
	eventWayClear              = "ground.way_ahead_clear"
	eventRunwayChangeWaits     = "ground.runway_change_waits"
	eventHoldSettled           = "ground.hold_settled"
	eventHoldReadBack          = "ground.hold_read_back"
	eventTaxiRouteRenewed      = "ground.taxi_route_renewed"
	eventTaxiRerouted          = "ground.taxi_rerouted"
	eventPassesStanding        = "ground.taxi_passes_standing"
	eventLockedAtJunction      = "ground.taxi_locked_at_junction"
)

// TaxiInstruction is what Ground told one aircraft to do on the surface, and
// how sure it is that the aircraft received it.
//
// Heard and ReadBack are separate. Heard is the aircraft's own delivery report,
// or evidence that it complied. ReadBack is the pilot saying the instruction
// back correctly.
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
	// HoldLine is the place on Path of the hold line HoldShort is about. Empty
	// is the runway the taxi ends at.
	HoldLine string `json:"holdLine,omitempty"`
	// Later is the hold shorts after that one, given with the route. Each is in
	// force from then on, and becomes HoldShort once the runway before it has
	// been crossed.
	Later []HoldPoint `json:"later,omitempty"`
	// HoldsReadBack is whether the pilot has read this route back with all its
	// hold shorts, which saying the rest of it again after a crossing does not
	// undo.
	HoldsReadBack bool `json:"holdsReadBack,omitempty"`
	// AskedAt is when the pilot was last given these words or asked for them. It
	// is kept only while they owe hold shorts (owesHoldShorts).
	AskedAt time.Time `json:"askedAt,omitzero"`
	// IssuedAt is when these words were said, kept until word of them comes.
	// Zero is not recorded, and counts as long ago.
	IssuedAt time.Time `json:"issuedAt,omitzero"`
	// Flow is the runway end the aircraft's traffic is moving toward: the
	// runway it was sent to, or the one the field was using when it was sent
	// somewhere else. Every runway the route meets is named by the end
	// pointing that way.
	Flow string `json:"flow,omitempty"`
	// Intersection is the taxiway of an intersection departure the pilot asked
	// for. Empty is a full-length departure.
	Intersection string `json:"intersection,omitempty"`
	// FieldRunway is the runway in use when this was issued. A taxi to it
	// follows the field when the runway in use changes; one to a different
	// runway the pilot asked for does not.
	FieldRunway string `json:"fieldRunway,omitempty"`
	// ChangeWaits is the runway the field has changed to while this taxi could
	// not be planned again, and since when (watchRunwayChange).
	ChangeWaits runwayChangeWaits `json:"changeWaits,omitzero"`
	// KeptFrom is the runway the field changed to that this taxi was not sent to,
	// because the aircraft was in line already (keepsRunway).
	KeptFrom string `json:"keptFrom,omitempty"`
	// The phrase is exactly what went out, so a correction or a repeat is the
	// same instruction rather than one rebuilt from state that has moved.
	contract.Phrase
	Heard     bool  `json:"heard,omitempty"`
	ReadBack  bool  `json:"readBack,omitempty"`
	Holding   bool  `json:"holding,omitempty"`
	Reminders uint8 `json:"reminders,omitempty"`
	// Taxi is the instruction as an element (contract/uplink.go), with the
	// path resolved to points when it was issued, so a repeat or a resumed
	// taxi carries it without the diagram.
	Taxi *contract.Element `json:"taxi,omitempty"`
	// Reserved is when the pavement this route holds was last taken or renewed
	// (renewRoute).
	Reserved time.Time `json:"reserved"`
	// ReservedTo is the hold line of the runway this route holds its pavement as
	// far as, where the rest is taken before the crossing (onward.go). Empty is
	// the whole route.
	ReservedTo string `json:"reservedTo,omitempty"`
	// GivenBack is that the rest was taken and given back while Tower could not clear
	// the crossing, and WayID the question of Tower's it was last taken for (way_back.go).
	GivenBack bool `json:"givenBack,omitempty"`
	// Standing is an arrival that has not moved since it was given this route where it
	// stood (stranded.go).
	Standing bool   `json:"standing,omitempty"`
	WayID    string `json:"wayId,omitempty"`
}

// taxiElement is a taxi instruction as an element: where to, the way, the
// taxiways said and the runways to stop before.
func taxiElement(field *diagram, i TaxiInstruction, holdShort []string) contract.Element {
	e := contract.Element{Kind: contract.ElementTaxi, Taxiways: i.Route}
	if i.DestinationRunway {
		e.Runway = i.Destination
		if strings.Contains(e.Runway, "/") && i.Flow != "" {
			e.Runway = i.Flow
		}
	} else {
		e.Fix = i.Destination
	}
	if len(holdShort) > 0 {
		e.HoldShort = holdShort
	}
	for _, id := range i.Path {
		if node, found := field.nodes[id]; found {
			e.Route = append(e.Route, geo.At(node.LatitudeDeg, node.LongitudeDeg))
		}
	}
	return e
}

// taxiElements is the instruction's element with the hold shorts it now
// carries, or none for an instruction from before elements were kept.
func (i *TaxiInstruction) taxiElements() []contract.Element {
	if i.Taxi == nil {
		return nil
	}
	e := *i.Taxi
	e.HoldShort = nil
	if holds := i.holds(); len(holds) > 0 {
		e.HoldShort = runwaysOf(holds)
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
	// InUse is the runway in use when the pilot asked. A request for it follows a
	// change of runway (followsTheChange).
	InUse string `json:"inUse,omitempty"`
}

// DeferredAct is an act heard alongside the one Ground worked first. It is a
// record only: retained slots never execute themselves.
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
	// Reminding is the last reminder about the taxi, until word of it comes
	// (reminder.go).
	Reminding *Reminder `json:"reminding,omitempty"`
	// Pushback is the push approved off the stand, or held for traffic, until
	// the taxi that follows it.
	Pushback *PushbackApproval `json:"pushback,omitempty"`
	// Unheard is where the last taxi instruction sent the aircraft, when it
	// never played in the cockpit and was withdrawn with its pavement. The
	// pilot's "say again" is a request for it, decided again rather than
	// recited.
	Unheard *UnheardTaxi `json:"unheard,omitempty"`
	// Stand is the gate held for this aircraft in the shared stand authority,
	// so a change of gate gives the old one back.
	Stand string `json:"stand,omitempty"`
	// StandHeldAt is when that gate was last held, and StandLostAt when Ground
	// last looked for another because somebody else had it (gate_kept.go).
	StandHeldAt time.Time `json:"standHeldAt,omitzero"`
	StandLostAt time.Time `json:"standLostAt,omitzero"`
	// Parked is an aircraft that taxied in to the stand it was sent to. Ground
	// expects no call from it, so none is offered as the expected one, until
	// the next push or taxi.
	Parked bool `json:"parked,omitempty"`
	// Landed is the landing Tower gave this aircraft to Ground after, until it has parked or is
	// sent out again (landed.go).
	Landed           *landing          `json:"landed,omitempty"`
	TaxiConversation *TaxiConversation `json:"taxiConversation,omitempty"`

	Progressive     bool   `json:"progressive,omitempty"`
	ProgressiveStep int    `json:"progressiveStep,omitempty"`
	AlertedRunway   string `json:"alertedRunway,omitempty"`
	// AlertID is the transmission that alert went out in.
	AlertID       string `json:"alertId,omitempty"`
	HandedToTower bool   `json:"handedToTower,omitempty"`
	// HandedRunway is the runway the pilot was last told to contact Tower for,
	// HandedAt when, and HandoffRepeats how many times since (repeatHandoff).
	// All of it is forgotten once it can lead to no more repeats
	// (forgetHandoff), so none of it is a record of where the pilot was sent.
	HandedRunway   string    `json:"handedRunway,omitempty"`
	HandedAt       time.Time `json:"handedAt,omitzero"`
	HandoffRepeats int       `json:"handoffRepeats,omitempty"`
	// HandedID is that call while nobody knows yet whether the pilot heard it.
	HandedID string `json:"handedId,omitempty"`
	// SpacingHeld is the aircraft this one was stopped behind on the taxiway,
	// until there is room to continue.
	SpacingHeld  string     `json:"spacingHeld,omitempty"`
	Merge        *mergeHold `json:"merge,omitempty"`
	ResumedMerge *mergeHold `json:"resumedMerge,omitempty"`
	// SpacingHeldAt is when it was stopped there, which decides when Ground
	// routes it round an aircraft that never moves (breakHeadOn). Zero is a
	// hold of unknown age and counts as old enough.
	SpacingHeldAt time.Time `json:"spacingHeldAt"`
	// Passes is the aircraft standing at a junction that this one is sent past, by the
	// published clearance (roomToPass), and LockedWith the one it has no way past.
	Passes     []string `json:"passes,omitempty"`
	LockedWith string   `json:"lockedWith,omitempty"`
	// HoldID is the "hold position" that said so while nobody knows yet whether
	// the pilot heard it, HoldAt when it was decided, and HoldUnheard whether
	// they are known not to have (hold_heard.go).
	HoldID      string    `json:"holdId,omitempty"`
	HoldAt      time.Time `json:"holdAt,omitzero"`
	HoldUnheard bool      `json:"holdUnheard,omitempty"`
	// HoldOwed is when the first of the holds dropped unsaid was decided (whileItFits).
	HoldOwed time.Time `json:"holdOwed,omitzero"`
	// ClearSince is since when the way ahead of a held aircraft has been clear.
	// Zero is traffic still there.
	ClearSince time.Time `json:"clearSince,omitzero"`
	// ResumedID is the last transmission that ended such a hold, and ResumedFrom
	// the aircraft it was behind, so a pilot who never heard it is still held.
	ResumedID   string `json:"resumedId,omitempty"`
	ResumedFrom string `json:"resumedFrom,omitempty"`
	// SentOnOwed is since when a pilot who reported traffic is owed "continue taxi", because
	// the words were too old before the channel was free (repeatSendFirst).
	SentOnOwed time.Time `json:"sentOnOwed,omitzero"`
	// RampHeld is the aircraft an arrival was stopped short of the stand for:
	// a departure coming out of the lane it is going into, or standing on
	// the stand it was sent to, or for either an aircraft standing on its way with no
	// route of its own (watchRamp). RampHeldAt is since when.
	RampHeld   string    `json:"rampHeld,omitempty"`
	RampHeldAt time.Time `json:"rampHeldAt"`
	// HeardCallsign is the callsign the pilot calls themselves, kept only while
	// the flight reports none, so this position can still address them.
	HeardCallsign string `json:"heardCallsign,omitempty"`
	// OfferedToTower is the runway Ground has asked Tower to take this aircraft
	// for and has not yet been answered about.
	OfferedToTower string `json:"offeredToTower,omitempty"`
	// OfferedPurpose is why, carried from the offer to the transfer because the
	// acceptance does not say which kind it is answering, and only a crossing
	// brings the aircraft back.
	OfferedPurpose string `json:"offeredPurpose,omitempty"`
	// TowerChannel is the channel of the Tower position the last offer was made
	// to, and the one the pilot is sent to, because only that position knows
	// why the aircraft is coming. Zero where the offer found no channel or the
	// state does not record it.
	TowerChannel contract.FrequencyHz `json:"towerChannel,omitempty"`

	// AwayAtTower is the runway this aircraft was lent to Tower to cross, and
	// empty whenever the aircraft is Ground's. A crossing is a loan: the taxi
	// is unfinished, and Ground accepts the hand-back only because this is set.
	AwayAtTower string `json:"awayAtTower,omitempty"`

	// HeldForTraffic is the pavement the last taxi request was stopped by, kept
	// so that the hold can be repeated, shown to an operator and checked
	// against the pilot's readback. A taxi instruction ends it.
	HeldForTraffic string `json:"heldForTraffic,omitempty"`
	// Held is that hold standing, whether or not the pavement has a name. A
	// conflict on an unnamed connector leaves HeldForTraffic empty.
	Held bool `json:"held,omitempty"`
	// WaitsFor is who holds, or stands on, the pavement this aircraft waits for: the last
	// recorded (way_refused.go). Nothing is decided from it.
	WaitsFor []string `json:"waitsFor,omitempty"`
	// HoldReadBack is the "hold position" standing now, for traffic before a
	// taxi or behind traffic on the way, read back. It takes the readback off
	// the menu. A hold said again clears it.
	HoldReadBack bool `json:"holdReadBack,omitempty"`

	// Asking is the transmission this controller heard, could not place, and
	// stood the pilot by about. The words are kept because a later activation
	// answers them.
	Asking *answer.Question `json:"asking,omitempty"`

	// RouteWatch is the aircraft against the route it was given, and Correction
	// the last time it was told it is off it, until that is heard.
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

// openTaxiConversation returns a copy only while the exchange is fresh. Expiry
// is checked at use time so a stale fragment cannot attach to a new request
// even if no timer fired while the frequency was quiet.
//
// A request held for traffic stays open until the taxi goes out: the window is
// for a request the pilot has not finished, not one Ground has yet to answer.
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

// pushbackRefused is a push asked for and not given: from somewhere that is not
// a stand, or a stand the aircraft taxis out of forward.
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
	// By is who holds that pavement, where it is reserved.
	By []string `json:"by,omitempty"`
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

// taxiFollowsTraffic is a taxi instruction issued behind somebody. It records
// what the pilot was told to look for; it gives this position no authority over
// the aircraft in front.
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
// something was already on it. Why is for whoever reads the journal, since the
// pilot hears the same hold either way: "reserved" is pavement another flight
// holds, and "unidentified" and "stale" are targets Ground cannot name or
// place.
type taxiHeldForTraffic struct {
	Where   string `json:"where,omitempty"`
	Why     string `json:"why"`
	Traffic string `json:"traffic,omitempty"`
	// By is who holds that pavement, where it is reserved.
	By []string `json:"by,omitempty"`
	// TrackID is that traffic in the picture, for going round it (refusedFor).
	TrackID      string           `json:"trackId,omitempty"`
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
	ID string    `json:"id"`
	At time.Time `json:"at,omitzero"`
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
	// NextHoldShort is where the rest of the route stops: another runway the
	// route meets, the destination runway, or nothing.
	NextHoldShort string `json:"nextHoldShort,omitempty"`
	// Holds is NextHoldShort with its place on the route, and those after it.
	Holds []HoldPoint `json:"holds,omitempty"`
	// Taxi is the element for the rest of the route, where that is not the whole.
	Taxi           *contract.Element `json:"taxi,omitempty"`
	Unspoken       bool              `json:"unspoken,omitempty"`
	IssuedAtTurn   uint64            `json:"issuedAtTurn,omitempty"`
	TransmissionID string            `json:"transmissionId,omitempty"`
	contract.Phrase
	// At is when the words were said.
	At time.Time `json:"at,omitzero"`
}
type incursionObserved struct {
	Runway string `json:"runway"`
	// ID is the alert, where it told the aircraft to hold position.
	ID string `json:"id,omitempty"`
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
	// ReservedTo is where the route is reserved to now that the pavement past
	// this runway has been taken, and nil where none was.
	ReservedTo *string `json:"reservedTo,omitempty"`
}

// handoffWithdrawn is this position taking back an offer Tower has not
// answered, because the reason to make it no longer holds.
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
	// At is when the pilot was told, and ID the call that told them. Zero
	// where there was nothing to say.
	At time.Time `json:"at,omitzero"`
	ID string    `json:"id,omitempty"`
}

// handoffRepeated is the pilot told to contact Tower once more.
type handoffRepeated struct {
	At time.Time `json:"at"`
	ID string    `json:"id,omitempty"`
}

// handoffSettled is what became of the last call to contact Tower. The minute
// a pilot is given to change frequency starts when they heard it. One never
// heard starts none, and is due again at once.
type handoffSettled struct {
	At        time.Time `json:"at"`
	Delivered bool      `json:"delivered"`
	// Unsaid is a repeat dropped for waiting too long for the channel. It does
	// not count toward handoffRepeats.
	Unsaid bool `json:"unsaid,omitempty"`
}

// handoffDone is the pilot seen on the Tower channel they were sent to.
type handoffDone struct{}

// forgetHandoff is nothing left to say again about contacting Tower.
func (s *State) forgetHandoff() {
	s.HandedRunway, s.HandedAt, s.HandoffRepeats, s.HandedID = "", time.Time{}, 0, ""
}

type coordinationSeen struct {
	Kind string `json:"kind"`
}

// endSpacingHold is an aircraft no longer held for traffic on its way.
func (s *State) endSpacingHold() {
	s.Merge = nil
	s.SpacingHeld, s.SpacingHeldAt = "", time.Time{}
	s.HoldID, s.HoldAt, s.HoldUnheard, s.ClearSince = "", time.Time{}, false, time.Time{}
	s.RampHeld, s.RampHeldAt = "", time.Time{}
	s.HoldReadBack = false
	s.LockedWith = ""
}

// flightSessionEnded carries nothing. It exists so the reset is recorded in the
// journal.
type flightSessionEnded struct{}

type deliveryRecorded = contract.DeliveryRecorded

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	if handled, err := s.applyWay(event); handled {
		return err
	}
	switch event.Kind {
	case eventFacilityWorked:
		payload, err := contract.DecodeEvent[facilityWorked](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Facility != "" && s.Facility != payload.Facility {
			// Another airport's position: everything remembered was about the
			// field the aircraft left.
			// Only a landing here is not: Tower tells of it before the first call.
			arrived := s.Landed
			*s = State{SchemaVersion: s.SchemaVersion}
			if arrived != nil && strings.EqualFold(arrived.Facility, payload.Facility) {
				s.Landed = arrived
			}
		}
		s.Facility = payload.Facility

	case eventArrivalReceived:
		payload, err := contract.DecodeEvent[landing](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.Landed, s.Parked = &payload, false

	case eventStandHeld:
		payload, err := contract.DecodeEvent[standHeld](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if payload.Issue == "" {
			s.Stand, s.StandHeldAt = payload.Stand, payload.At
		}

	case eventStandLost:
		payload, err := contract.DecodeEvent[standLost](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.StandLostAt = payload.At

	case eventFlightSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleGround, event); err != nil {
			return err
		}
		// A new session in the same airframe is a different journey. The whole
		// state is discarded rather than named fields, so no field can be
		// missed.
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
		s.Parked, s.Landed = false, nil

	case eventPushbackHeld:
		payload, err := contract.DecodeEvent[pushbackHeld](contract.RoleGround, event)
		if err != nil {
			return err
		}
		approval := payload.Approval
		s.Pushback = &approval
		s.Parked, s.Landed = false, nil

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
		// The request stays open, so the destination the pilot already gave is
		// still there when the taxiway clears.
		conversation := payload.Conversation
		s.TaxiConversation = &conversation
		s.HeldForTraffic, s.Held = payload.Where, true
		s.WaitsFor = payload.waitsFor()
		s.HoldReadBack = false
		if payload.Supersedes != "" && s.Taxi != nil && s.Taxi.ID == payload.Supersedes {
			s.Taxi = nil
			s.Parked = false
			s.Progressive = false
			s.ProgressiveStep = 0
		}

	case eventWayRefused:
		payload, err := contract.DecodeEvent[wayRefused](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.WaitsFor = payload.By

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
		if instruction.DestinationRunway {
			s.Landed = nil
		}
		s.Unheard = nil
		// The push is over: this is the taxi it was for.
		s.Pushback = nil
		s.TaxiConversation = nil
		// The hold is over: this is what it was holding the aircraft for.
		s.HeldForTraffic, s.Held, s.WaitsFor = "", false, nil
		// And any hold on the way: a new route is the instruction to taxi.
		s.endSpacingHold()
		s.Passes = nil
		s.ResumedFrom, s.ResumedID, s.ResumedMerge, s.SentOnOwed = "", "", nil, time.Time{}
		s.AlertedRunway, s.AlertID = "", ""
		s.ProgressiveStep = 0
		// Issuing a taxi is this position taking the aircraft, so everything
		// about having given it away is cleared. A stale HandedToTower would
		// otherwise stop Ground handing it over again.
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
			s.Taxi.Reserved, s.Taxi.ReservedTo = payload.Reserved, payload.ReservedTo
			if len(payload.Holds) > 0 {
				owed := s.Taxi.owesHoldShorts()
				s.Taxi.setHolds(payload.Holds)
				if !owed && s.Taxi.owesHoldShorts() {
					s.Taxi.AskedAt = payload.Reserved
				}
			}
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
			s.Taxi.Reminders, s.Taxi.IssuedAt = 0, time.Time{}
			s.markerDone(payload.ID)
			if payload.ReadBack {
				s.Taxi.ReadBack, s.Taxi.HoldsReadBack = true, true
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
			s.RouteWatch = RouteWatch{Joined: true, OwedSince: s.Correction.Since, HeldSince: s.Correction.HeldSince}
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
			s.AlertedRunway, s.AlertID = "", ""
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
			s.Parked, s.Landed = !s.Taxi.DestinationRunway, nil
			s.Taxi = nil
			s.Progressive = false
			s.ProgressiveStep = 0
			s.forgetHandoff()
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
			s.Taxi.AskedAt = payload.At
		}

	case eventReminderDecided:
		payload, err := contract.DecodeEvent[Reminder](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.Reminding = &payload

	case eventReminderSettled:
		payload, err := contract.DecodeEvent[reminderSettled](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.reminderSettled(payload)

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
		s.AlertedRunway, s.AlertID = payload.Runway, payload.ID

	case eventIncursionCleared:
		if _, err := contract.DecodeEvent[incursionCleared](contract.RoleGround, event); err != nil {
			return err
		}
		s.AlertedRunway, s.AlertID = "", ""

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
		s.Merge = payload.Merge
		s.SpacingHeld = payload.TrackID
		s.SpacingHeldAt = payload.At
		s.RampHeld, s.RampHeldAt = "", time.Time{}
		if payload.Ramp {
			s.RampHeld, s.RampHeldAt = payload.TrackID, payload.At
		}
		s.ClearSince = time.Time{}
		if payload.ID != "" {
			s.HoldID, s.HoldAt, s.HoldUnheard = payload.ID, payload.At, false
			s.HoldReadBack = false
			s.Passes, s.LockedWith = nil, ""
		}

	case eventPassesStanding:
		payload, err := contract.DecodeEvent[junctionPair](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.Passes, s.LockedWith = append(slices.Clone(s.Passes), payload.TrackID), ""

	case eventLockedAtJunction:
		payload, err := contract.DecodeEvent[junctionPair](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.LockedWith = payload.TrackID

	case eventRunwayKeptInLine:
		payload, err := contract.DecodeEvent[runwayKeptInLine](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil {
			s.Taxi.KeptFrom = payload.InUse
		}

	case eventRunwayChangeWaits:
		payload, err := contract.DecodeEvent[runwayChangeWaits](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.Taxi != nil {
			s.Taxi.ChangeWaits = payload
		}

	case eventWayClear:
		payload, err := contract.DecodeEvent[wayClear](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.SpacingHeld != "" {
			s.ClearSince = payload.Since
		}

	case eventHoldSettled:
		payload, err := contract.DecodeEvent[holdSettled](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.HoldID, s.HoldUnheard = "", !payload.Delivered
		if payload.Unsaid && s.Merge == nil {
			if s.HoldOwed.IsZero() {
				s.HoldOwed = s.HoldAt
			}
			s.endSpacingHold()
		} else {
			s.HoldOwed = time.Time{}
		}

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
			if payload.ReservedTo != nil {
				s.Taxi.ReservedTo, s.Taxi.GivenBack = *payload.ReservedTo, false
			}
		}

	case eventSpacingResumed:
		payload, err := contract.DecodeEvent[spacingResumed](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.ResumedMerge = s.Merge
		s.ResumedID, s.ResumedFrom = payload.ID, s.SpacingHeld
		s.endSpacingHold()

	case eventSentOnSettled:
		payload, err := contract.DecodeEvent[sentOnSettled](contract.RoleGround, event)
		if err != nil {
			return err
		}
		if s.SentOnOwed = payload.Owed; !payload.Owed.IsZero() {
			s.ResumedID = ""
		}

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
		s.WaitsFor = nil
		if s.Taxi != nil {
			s.Taxi.WayID = ""
			if payload.ReservedTo != nil {
				s.Taxi.ReservedTo, s.Taxi.GivenBack = *payload.ReservedTo, false
			}
		}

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
		// Blank where nothing was said: Tower already had the aircraft.
		s.HandedRunway, s.HandedAt, s.HandoffRepeats, s.HandedID = "", payload.At, 0, payload.ID
		if !payload.At.IsZero() {
			s.HandedRunway = payload.Runway
		}
		if payload.Purpose == handoffForCrossing {
			// Lent, not given: this position expects the aircraft back with the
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

	case eventHandoffRepeated:
		payload, err := contract.DecodeEvent[handoffRepeated](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.HandedAt, s.HandedID = payload.At, payload.ID
		s.HandoffRepeats++
		if s.HandoffRepeats >= handoffRepeats {
			// The last one. Only word that it was never said leads to another,
			// and that brings its own time.
			s.HandedAt = time.Time{}
		}

	case eventHandoffSettled:
		payload, err := contract.DecodeEvent[handoffSettled](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.HandedAt, s.HandedID = payload.At, ""
		if !payload.Delivered {
			s.HandedAt = payload.At.Add(-handoffRepeatAfter)
		}
		if payload.Unsaid && s.HandoffRepeats > 0 {
			s.HandoffRepeats--
		}
		if s.HandoffRepeats >= handoffRepeats {
			s.forgetHandoff()
		}

	case eventHandoffDone:
		if _, err := contract.DecodeEvent[handoffDone](contract.RoleGround, event); err != nil {
			return err
		}
		s.forgetHandoff()

	case eventTaxiBegun:
		if s.Taxi != nil {
			s.Taxi.Standing = false
		}

	case eventTaxiResumed:
		payload, err := contract.DecodeEvent[taxiResumed](contract.RoleGround, event)
		if err != nil {
			return err
		}
		s.AwayAtTower = ""
		if s.Taxi == nil {
			break
		}
		// Across a runway, so no longer holding for traffic on the near side, and
		// with nothing to continue from.
		s.endSpacingHold()
		s.ResumedID, s.ResumedFrom, s.ResumedMerge = "", "", nil
		// Back from across a runway, which Tower may have put it over by another
		// taxiway than the route's.
		s.RouteWatch = RouteWatch{}
		// The instruction is the same one; what changed is where it stops and
		// that the remainder has been spoken again, so it needs a new readback.
		s.Taxi.setHolds(payload.Holds)
		s.Taxi.HoldShort = payload.NextHoldShort
		if payload.Taxi != nil {
			s.Taxi.Taxi = payload.Taxi
		}
		s.Taxi.Holding = false
		if payload.TransmissionID != "" {
			s.Taxi.ID = payload.TransmissionID
			s.Taxi.Phrase = payload.Phrase
			s.Taxi.IssuedAtTurn = payload.IssuedAtTurn
			s.Taxi.Unspoken, s.Taxi.IssuedAt = payload.Unspoken, payload.At
			s.Taxi.Crossed = ""
			if payload.Unspoken {
				s.Taxi.Crossed = payload.Crossed
			}
			s.Taxi.Heard = false
			s.Taxi.ReadBack = false
			s.Taxi.Reminders = 0
		}
		s.AlertedRunway, s.AlertID = "", ""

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
	if !s.HandedToTower && s.AwayAtTower == "" {
		// Ground's aircraft again, whichever event made it so.
		s.forgetHandoff()
	}
	if s.Taxi != nil && !s.Taxi.owesHoldShorts() {
		s.Taxi.AskedAt = time.Time{}
	}
	return nil
}

// spacingHeld is a taxiing aircraft stopped behind another on the taxiway.
type spacingHeld struct {
	Merge   *mergeHold `json:"merge,omitempty"`
	TrackID string     `json:"trackId"`
	Meters  float64    `json:"meters"`
	At      time.Time  `json:"at"`
	// Ramp is a hold short of the stand for a departure coming out of it,
	// which ends when the departure has gone rather than when there is room.
	Ramp bool `json:"ramp,omitempty"`
	// ID is the transmission that said so. Empty is a hold already given, now
	// standing for this aircraft.
	ID string `json:"id,omitempty"`
}

// junctionPair is another aircraft standing at the junction this one comes to.
type junctionPair struct {
	TrackID string `json:"trackId"`
	Traffic string `json:"traffic,omitempty"`
	Node    string `json:"node,omitempty"`
}

// runwayChangeWaits is a new runway the aircraft could not be taxied to yet.
type runwayChangeWaits struct {
	Runway string    `json:"runway"`
	Since  time.Time `json:"since"`
}

// wayClear is the way ahead of a held aircraft found clear.
type wayClear struct {
	Since time.Time `json:"since"`
}

// holdSettled is word of whether the pilot heard the hold.
type holdSettled struct {
	Delivered bool `json:"delivered,omitempty"`
	// Unsaid is one dropped because it had come too late: the pilot was never told.
	Unsaid bool `json:"unsaid,omitempty"`
}

// holdReadBack is the standing "hold position" read back correctly.
type holdReadBack struct{}

// spacingResumed is the taxi continued once there was room.
type spacingResumed struct {
	Meters float64 `json:"meters,omitempty"`
	// ID is the transmission that said to go on.
	ID string `json:"id,omitempty"`
}

// sentOnSettled is what became of the "continue taxi" a pilot who reported traffic was given:
// since when it is owed where it was never said, and nothing where it was heard or not needed.
type sentOnSettled struct {
	Owed time.Time `json:"owed,omitzero"`
}

// facilityWorked is the airport this record is about, recorded when the
// aircraft is first worked on this position's frequency there and again when
// it is on the same position's frequency at another field.
type facilityWorked = contract.FacilityWorked

// standHeld is a gate taken for this aircraft, or one that could not be
// recorded as taken because the authority did not answer.
type standHeld struct {
	Stand string    `json:"stand"`
	Issue string    `json:"issue,omitempty"`
	At    time.Time `json:"at,omitzero"`
}

// standLost is a gate this aircraft is taxiing to that somebody else has: held
// for another flight, or with another aircraft parked on it.
type standLost struct {
	Stand string    `json:"stand"`
	Why   string    `json:"why"`
	At    time.Time `json:"at"`
}

// heldForTraffic is whether a taxi request is being held for traffic.
// HeldForTraffic is checked too because older stored state has no Held.
func (s *State) heldForTraffic() bool { return s.Held || s.HeldForTraffic != "" }

// taxiRouteRenewed is the pavement a taxi route holds taken again, so it does
// not lapse under an aircraft still on it.
type taxiRouteRenewed struct {
	At time.Time `json:"at"`
	// ReservedTo is where the route is reserved to, where that has changed.
	ReservedTo *string `json:"reservedTo,omitempty"`
}

// taxiRerouted is a taxi planned again round an aircraft that was standing
// in the way and was not going to move: a head-on, a departure held where an
// arrival had to pass, or an arrival's stand still occupied. The new route is
// the taxiIssued beside it; this says why.
type taxiRerouted struct {
	Around []string `json:"around"`
	Why    string   `json:"why"`
}
