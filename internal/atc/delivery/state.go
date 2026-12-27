package delivery

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Delivery's private events. Each is namespaced to this role, because no other
// controller may decode this state and the runtime refuses an outcome carrying
// another role's event.
const (
	eventContactEstablished    = "delivery.contact_established"
	eventPilotTurnObserved     = "delivery.pilot_turn_observed"
	eventProfileSelected       = "delivery.profile_selected"
	eventEmergencyDeclared     = "delivery.emergency_declared"
	eventRequestAmbiguous      = "delivery.request_ambiguous"
	eventPoorlyHeard           = "delivery.poorly_heard"
	eventIdentityUnsettled     = "delivery.identity_unsettled"
	eventQuestionAsked         = "delivery.question_asked"
	eventAcknowledged          = "delivery.acknowledged"
	eventRedirected            = "delivery.redirected"
	eventNotDepartingHere      = "delivery.not_departing_here"
	eventCancelled             = "delivery.cancelled"
	eventRefused               = "delivery.refused"
	eventDepartureRequested    = "delivery.departure_requested"
	eventSessionEnded          = "delivery.session_ended"
	eventRequestNoted          = "delivery.request_noted"
	eventClearanceIssued       = "delivery.clearance_issued"
	eventTransmissionConfirmed = "delivery.transmission_confirmed"
	eventClearanceWithdrawn    = "delivery.clearance_withdrawn"
	eventReadbackRejected      = "delivery.readback_rejected"
	eventReadbackIncomplete    = "delivery.readback_incomplete"
	eventReadbackOverdue       = "delivery.readback_overdue"
	eventHandedToGround        = "delivery.handed_to_ground"
	eventSquawkConfirmed       = "delivery.squawk_confirmed"
	eventSquawkQueried         = "delivery.squawk_queried"
	eventFieldUnavailable      = "delivery.field_unavailable"
	eventCoordinationSeen      = "delivery.coordination_received"
	eventDeliveryRecorded      = "delivery.delivery_recorded"
	eventStripPosted           = "delivery.strip_posted"
	eventStripWithdrawn        = "delivery.strip_withdrawn"
	eventCodeUnreserved        = "delivery.code_unreserved"
	eventCodeReleased          = "delivery.code_released"
	eventTransmissionPending   = "delivery.transmission_pending"
	eventTransmissionFailed    = "delivery.transmission_failed"
	eventClearanceVoid         = "delivery.clearance_void"
	eventTurnUnplaced          = "delivery.turn_unplaced"
	eventQuestionAnswered      = "delivery.question_answered"
	eventQuestionElsewhere     = "delivery.question_elsewhere"
	eventQuestionUnanswered    = "delivery.question_unanswered"
	eventQuestionRetired       = "delivery.question_retired"
	eventQuestionDeferred      = "delivery.question_deferred"
	eventQuestionPrepared      = "delivery.question_prepared"
)

// Request is what the pilot has told this controller so far about a clearance
// they have not been given yet. The destination and the altitude often come in
// separate transmissions, so the first has to be kept while the second is asked
// for.
type Request struct {
	Rules           Rules  `json:"rules"`
	DestinationICAO string `json:"destinationIcao,omitempty"`
	AltitudeFt      int    `json:"altitudeFt,omitempty"`
	// AskedAt is when the pilot last added something to it. A request goes stale
	// after requestWindow, so an old answer is not used for a new request.
	AskedAt time.Time `json:"askedAt"`
}

// Source is where an element of a clearance came from, so the record shows
// which elements were read off the plan and which the pilot said.
type Source string

const (
	// SourceSpoken is the pilot saying it on the radio.
	SourceSpoken Source = "spoken"
	// SourceFiled is it being read from the filed plan.
	SourceFiled Source = "filed"
)

// Rules is what a departure was cleared under. It is never inferred: the pilot
// says which one they want.
type Rules string

const (
	RulesIFR Rules = "ifr"
	RulesVFR Rules = "vfr"
)

// State is private to Delivery. No other controller may import or decode it.
type State struct {
	SchemaVersion      uint16 `json:"schemaVersion"`
	ContactEstablished bool   `json:"contactEstablished"`
	PilotTurns         uint64 `json:"pilotTurns"`
	LastIntent         string `json:"lastIntent,omitempty"`

	// Requested is the clearance being negotiated; Clearance is the one that was
	// issued. Issuing a clearance clears Requested.
	Requested *Request   `json:"requested,omitempty"`
	Clearance *Clearance `json:"clearance,omitempty"`
	// Departure is the departure procedure the pilot asked for and was given, or
	// their asking for none. It outlives the clearance it went into, because an
	// amended level does not change how the pilot wants to leave. A new session
	// clears it.
	Departure *DepartureChoice `json:"departure,omitempty"`

	HandedToGround bool `json:"handedToGround,omitempty"`
	// GroundHz is the channel the aircraft was sent to, used to recognise the
	// pilot reading it back.
	GroundHz        contract.FrequencyHz `json:"groundHz,omitempty"`
	SquawkConfirmed bool                 `json:"squawkConfirmed,omitempty"`
	SquawkPrompts   uint8                `json:"squawkPrompts,omitempty"`

	// Pending is every transmission that changed something and that the radio
	// has not reported on yet, kept so it can be undone if it did not arrive.
	Pending []Pending `json:"pending,omitempty"`

	// Profile is whose procedure this flight is being worked under. Readback
	// policy follows from it.
	Profile string `json:"profile,omitempty"`

	// AlsoHeard is what the last transmission said besides the act that was
	// answered, and Emergency is whether this aircraft has declared one.
	AlsoHeard []string `json:"alsoHeard,omitempty"`
	Emergency bool     `json:"emergency,omitempty"`

	// Callsign is the name this session was established under, PlanFingerprint
	// the plan it was composed against, and LastDecidedAt the last time a
	// pilot's turn was decided. They show when the aircraft is on a different
	// flight from the one remembered.
	Callsign        string    `json:"callsign,omitempty"`
	PlanFingerprint string    `json:"planFingerprint,omitempty"`
	LastDecidedAt   time.Time `json:"lastDecidedAt"`

	// Asking is the transmission this controller could not place and stood the
	// pilot by about. The words are kept because a later activation answers
	// them. It is one question and not a queue: a second one replaces the first.
	Asking *answer.Question `json:"asking,omitempty"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
	LastFieldIssue      string `json:"lastFieldIssue,omitempty"`
}

func initialState() State { return State{SchemaVersion: stateSchema} }

// openRequest is the clearance still being negotiated, or nil. A request older
// than requestWindow is ignored so that it is not merged into a new one.
func (s *State) openRequest(at time.Time) *Request {
	if s.Requested == nil {
		return nil
	}
	if at.Sub(s.Requested.AskedAt) > requestWindow {
		return nil
	}
	request := *s.Requested
	return &request
}

func encodeState(state State) json.RawMessage {
	return contract.EncodeState(contract.RoleDelivery, state)
}

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleDelivery, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

type contactEstablished struct {
	Callsign string `json:"callsign"`
}
type pilotTurnObserved struct {
	Intent         string `json:"intent"`
	JudgementIssue string `json:"judgementIssue,omitempty"`
	// At is when this turn was decided, and PlanFingerprint the plan it was
	// decided against. They ride on this event because one of their own would
	// take a state version and make slower turns fail to commit.
	At time.Time `json:"at"`
	// Empty when no plan was read, which leaves the recorded fingerprint alone.
	PlanFingerprint string `json:"planFingerprint,omitempty"`
	// Also is every other act heard in this transmission. Only one is answered,
	// so the rest are recorded here.
	Also []string `json:"also,omitempty"`
}

// emergencyDeclared is a pilot saying something is wrong. Distress and urgency
// are kept apart (7110.65BB 10-1-1 b) because only distress has the right of
// way over all other air traffic (2-1-4 a).
type emergencyDeclared struct {
	Distress bool   `json:"distress"`
	Problem  string `json:"problem,omitempty"`
}

// poorlyHeard is a transmission too doubtful to act on. The confidence is
// recorded so an operator can see why the pilot was refused.
type poorlyHeard struct {
	Intent     string  `json:"intent"`
	Confidence float64 `json:"confidence"`
}

// identityUnsettled is the pilot's callsign and the flight's not matching. Both
// are recorded so an operator can see why the pilot was refused.
type identityUnsettled struct {
	Claimed string `json:"claimed,omitempty"`
	Known   string `json:"known,omitempty"`
	Intent  string `json:"intent"`
}

// questionAsked is the pilot asking about a clearance. Answered records whether
// there was one to answer from.
type questionAsked struct {
	Element  string `json:"element,omitempty"`
	Answered bool   `json:"answered"`
}

// cancelled is the pilot giving a clearance back. Held records whether there
// was one.
type cancelled struct {
	Held  bool   `json:"held"`
	ID    string `json:"id,omitempty"`
	Rules string `json:"rules,omitempty"`
}

// refused is the pilot saying they cannot accept what was issued. It does not
// withdraw the clearance.
type refused struct {
	Element string `json:"element,omitempty"`
	Held    bool   `json:"held"`
	ID      string `json:"id,omitempty"`
}

// DepartureChoice is the pilot's own choice of departure: a published SID by
// its identifier, or none at all. Only a choice this controller granted is
// held.
type DepartureChoice struct {
	Ident      string    `json:"ident,omitempty"`
	Transition string    `json:"transition,omitempty"`
	None       bool      `json:"none,omitempty"`
	At         time.Time `json:"at"`
}

// departureRequested is the pilot asking for a departure procedure, and what
// came of it. Ident is the published identifier it resolved to, never the
// model's text; Refused is why it was not granted, empty when it was.
type departureRequested struct {
	Ident      string    `json:"ident,omitempty"`
	Transition string    `json:"transition,omitempty"`
	None       bool      `json:"none,omitempty"`
	Refused    string    `json:"refused,omitempty"`
	At         time.Time `json:"at"`
}

// acknowledged is a pilot saying they heard and wanting nothing.
type acknowledged struct{}

// notDepartingHere is a clearance request from an aircraft this position does
// not clear out: airborne, or on the ground at another airport. The distance is
// recorded so an operator can see why the pilot was refused.
type notDepartingHere struct {
	Placement  string  `json:"placement"`
	Airport    string  `json:"airport,omitempty"`
	DistanceNM float64 `json:"distanceNm,omitempty"`
}

// stripPosted and stripWithdrawn are what became of the public record. Both
// carry the clearance ID, because a flight can have had several and only one is
// on the board. Issue is empty when the store did what was asked.
type stripPosted struct {
	ClearanceID string `json:"clearanceId"`
	Posted      bool   `json:"posted"`
	ReadBack    bool   `json:"readBack,omitempty"`
	Issue       string `json:"issue,omitempty"`
}

type stripWithdrawn struct {
	ClearanceID string `json:"clearanceId"`
	Reason      string `json:"reason,omitempty"`
	Issue       string `json:"issue,omitempty"`
}

// codeUnreserved is a transponder code that went out without the pool having
// reserved it, so another aircraft may hold it too. Reason is the pool's error.
type codeUnreserved struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// codeReleased is a code going back to the pool, with why. Issue is set when
// the pool failed to take it, which leaves the code reserved until its lease
// runs out.
type codeReleased struct {
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
	Issue  string `json:"issue,omitempty"`
}

// transmissionPending is something this controller said that changed something,
// recorded so the change can be undone if the aircraft never receives it.
type transmissionPending struct {
	ID       string      `json:"id"`
	Kind     pendingKind `json:"kind"`
	At       time.Time   `json:"at"`
	Previous *Clearance  `json:"previous,omitempty"`
	For      string      `json:"for,omitempty"`
}

// transmissionFailed is the radio saying a transmission did not arrive. Kind
// says what it meant, which decides how it is undone.
type transmissionFailed struct {
	ID     string      `json:"id"`
	Kind   pendingKind `json:"kind"`
	Reason string      `json:"reason,omitempty"`
}

// clearanceVoid is a void time arriving. Departed records that the aircraft had
// already left, so nothing is voided.
type clearanceVoid struct {
	ID       string `json:"id"`
	Departed bool   `json:"departed,omitempty"`
}

// redirected is a request this position cannot grant, sent to the one that can.
// Published is how many distinct frequencies the field publishes for that role.
type redirected struct {
	To        string `json:"to"`
	Published int    `json:"published"`
}

// requestAmbiguous is one transmission that wanted two things this controller
// must not choose between. Heard names every act in it.
type requestAmbiguous struct {
	Reason string   `json:"reason"`
	Heard  []string `json:"heard,omitempty"`
}
type requestNoted struct {
	Request Request `json:"request"`
}

// flightSessionEnded is this controller discarding its state because the
// aircraft is on a different flight.
type flightSessionEnded struct {
	Reason string `json:"reason"`
	// Callsign and Profile describe the session that ended.
	Callsign string `json:"callsign,omitempty"`
	Profile  string `json:"profile,omitempty"`
}

// profileSelected records whose procedure this position is working to, and
// whether the field's own country chose it. Country is the raw published value.
type profileSelected struct {
	Profile    string `json:"profile"`
	Country    string `json:"country,omitempty"`
	Recognised bool   `json:"recognised"`
}
type clearanceIssued struct {
	Clearance Clearance `json:"clearance"`
}

// transmissionConfirmed is the aircraft demonstrably receiving something
// Delivery said, either by its own delivery report or by reading it back.
type transmissionConfirmed struct {
	ID       string `json:"id"`
	ReadBack bool   `json:"readBack,omitempty"`
	// At is when a readback confirmed it.
	At time.Time `json:"at"`
}
type clearanceWithdrawn struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}
type readbackRejected struct {
	ID       string `json:"id"`
	Element  string `json:"element"`
	Expected string `json:"expected,omitempty"`
	Heard    string `json:"heard,omitempty"`
}

// readbackIncomplete is an element that had to come back and did not. Abandoned
// records that this controller stopped asking: the clearance stands, but later
// positions must not treat it as read back.
type readbackIncomplete struct {
	ID        string `json:"id"`
	Element   string `json:"element"`
	Abandoned bool   `json:"abandoned,omitempty"`
}

type readbackOverdue struct {
	ID string `json:"id"`
}
type handedToGround struct {
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
}
type squawkConfirmed struct {
	Squawk string `json:"squawk"`
	Source string `json:"source"`
}
type squawkQueried struct {
	Expected string `json:"expected"`
	Observed string `json:"observed,omitempty"`
}
type fieldUnavailable struct {
	Airport string `json:"airport,omitempty"`
	Reason  string `json:"reason"`
}
type coordinationSeen struct {
	Kind string `json:"kind"`
}
type deliveryRecorded = contract.DeliveryRecorded

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	switch event.Kind {
	case eventContactEstablished:
		payload, err := contract.DecodeEvent[contactEstablished](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.ContactEstablished = true
		// A different callsign later means a different flight.
		s.Callsign = payload.Callsign

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		if !payload.At.IsZero() {
			s.LastDecidedAt = payload.At
		}
		if payload.PlanFingerprint != "" {
			s.PlanFingerprint = payload.PlanFingerprint
		}
		s.AlsoHeard = payload.Also

	case eventSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleDelivery, event); err != nil {
			return err
		}
		// The same reset the handler decided against.
		*s = freshSession(*s)

	case eventEmergencyDeclared:
		if _, err := contract.DecodeEvent[emergencyDeclared](contract.RoleDelivery, event); err != nil {
			return err
		}
		s.Emergency = true

	case eventPoorlyHeard:
		if _, err := contract.DecodeEvent[poorlyHeard](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventCancelled:
		if _, err := contract.DecodeEvent[cancelled](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventRefused:
		if _, err := contract.DecodeEvent[refused](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventDepartureRequested:
		payload, err := contract.DecodeEvent[departureRequested](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if payload.Refused == "" {
			s.Departure = &DepartureChoice{
				Ident: payload.Ident, Transition: payload.Transition,
				None: payload.None, At: payload.At,
			}
		}

	case eventQuestionAsked:
		if _, err := contract.DecodeEvent[questionAsked](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventAcknowledged:
		if _, err := contract.DecodeEvent[acknowledged](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventRedirected:
		if _, err := contract.DecodeEvent[redirected](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventNotDepartingHere:
		if _, err := contract.DecodeEvent[notDepartingHere](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventStripPosted:
		payload, err := contract.DecodeEvent[stripPosted](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ClearanceID {
			s.Clearance.Posted = payload.Posted
		}

	case eventStripWithdrawn:
		if _, err := contract.DecodeEvent[stripWithdrawn](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventCodeUnreserved:
		if _, err := contract.DecodeEvent[codeUnreserved](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventCodeReleased:
		if _, err := contract.DecodeEvent[codeReleased](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventIdentityUnsettled:
		if _, err := contract.DecodeEvent[identityUnsettled](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventRequestAmbiguous:
		if _, err := contract.DecodeEvent[requestAmbiguous](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventProfileSelected:
		payload, err := contract.DecodeEvent[profileSelected](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.Profile = payload.Profile

	case eventRequestNoted:
		payload, err := contract.DecodeEvent[requestNoted](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		request := payload.Request
		s.Requested = &request

	case eventClearanceIssued:
		payload, err := contract.DecodeEvent[clearanceIssued](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		clearance := payload.Clearance
		// The request is complete, and its contents are now in the clearance.
		s.Requested = nil
		s.Clearance = &clearance
		// A new clearance supersedes everything that followed the old one.
		s.HandedToGround = false
		s.SquawkConfirmed = false
		s.SquawkPrompts = 0

	case eventTransmissionPending:
		payload, err := contract.DecodeEvent[transmissionPending](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.awaiting(Pending{
			ID: payload.ID, Kind: payload.Kind, At: payload.At, Previous: payload.Previous, For: payload.For,
		})

	case eventClearanceVoid:
		payload, err := contract.DecodeEvent[clearanceVoid](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID && !payload.Departed {
			// Marked, not deleted: only the authority to depart is lost.
			s.Clearance.Void = true
		}

	case eventTransmissionFailed:
		payload, err := contract.DecodeEvent[transmissionFailed](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		// Settled first, so a result that arrives twice compensates once.
		if entry, found := s.settled(payload.ID); found {
			unsaid := entry.Kind == pendingMarker || payload.Reason == contract.DeliveryStale
			s.compensate(entry, unsaid)
			s.reminderSettled(entry, unsaid)
		}

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if entry, found := s.settled(payload.ID); found {
			s.reminderSettled(entry, false)
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.Heard = true
			s.Clearance.Reminders, s.Clearance.ReminderOwedSince = 0, time.Time{}
			s.markerDone(payload.ID)
			if payload.ReadBack {
				s.Clearance.ReadBack = true
				if !payload.At.IsZero() {
					s.Clearance.ReadBackAt = payload.At
				}
			}
		}

	case eventClearanceWithdrawn:
		payload, err := contract.DecodeEvent[clearanceWithdrawn](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			// Everything that depended on the clearance goes with it.
			s.Clearance = nil
			s.HandedToGround = false
			s.SquawkConfirmed = false
			s.SquawkPrompts = 0
		}

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleDelivery, event); err != nil {
			return err
		}

	case eventReadbackIncomplete:
		payload, err := contract.DecodeEvent[readbackIncomplete](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if s.Clearance == nil || s.Clearance.ID != payload.ID {
			break
		}
		if payload.Abandoned {
			s.Clearance.Unacknowledged = true
			s.Clearance.AskedFor = ""
			break
		}
		s.Clearance.Asked++
		s.Clearance.AskedFor = payload.Element

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.Reminders++
		}

	case eventHandedToGround:
		payload, err := contract.DecodeEvent[handedToGround](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.HandedToGround = true
		s.GroundHz = payload.FrequencyHz

	case eventSquawkConfirmed:
		if _, err := contract.DecodeEvent[squawkConfirmed](contract.RoleDelivery, event); err != nil {
			return err
		}
		s.SquawkConfirmed = true

	case eventSquawkQueried:
		if _, err := contract.DecodeEvent[squawkQueried](contract.RoleDelivery, event); err != nil {
			return err
		}
		// Not reset by a later match, so an aircraft with the wrong code is not
		// asked about it on every report.
		s.SquawkPrompts++
		s.SquawkConfirmed = false

	case eventFieldUnavailable:
		payload, err := contract.DecodeEvent[fieldUnavailable](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.LastFieldIssue = payload.Reason

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure = ""
		} else {
			s.LastDeliveryFailure = payload.Reason
		}

	default:
		return fmt.Errorf("delivery: cannot reduce foreign or unknown event %q", event.Kind)
	}
	return nil
}
