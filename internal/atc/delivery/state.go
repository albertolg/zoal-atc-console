package delivery

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Delivery's private vocabulary. Every one of these is namespaced to this role
// because no other controller may decode this state, and the runtime refuses an
// outcome carrying somebody else's event.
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
// they have not been given yet.
//
// A clearance takes two things Delivery cannot supply — where they are going
// and how high — and a pilot rarely says both in one breath. Without somewhere
// to put the first answer, asking for the second throws it away: the console
// asks for a destination, is told one, asks for an altitude, is told one, and
// asks for the destination again, forever. That is not a hypothetical. It is
// what a pilot with no filed plan actually got.
//
// This is the strip a controller writes on while they talk.
type Request struct {
	Rules           Rules  `json:"rules"`
	DestinationICAO string `json:"destinationIcao,omitempty"`
	AltitudeFt      int    `json:"altitudeFt,omitempty"`
	// AskedAt is when the pilot last added something to it. A request goes
	// stale rather than standing forever: an identifier somebody gave twenty
	// minutes ago is not the answer to a question asked now, and clearing an
	// aircraft to it would be reading a strip somebody else wrote.
	AskedAt time.Time `json:"askedAt"`
}

// Source is where an element of a clearance came from.
//
// It matters beyond bookkeeping. "Cleared as filed" is real phraseology for
// deferring to a route both parties already have, and a polite fiction when the
// console is deferring to one it has never seen; the difference is only
// visible if the clearance records which elements it read and which it was
// told.
type Source string

const (
	// SourceSpoken is the pilot saying it on the radio, which is what they
	// intend now.
	SourceSpoken Source = "spoken"
	// SourceFiled is it being read off the strip, which is what they intended
	// when they filed.
	SourceFiled Source = "filed"
)

// Rules is what a departure was cleared under. It is not a phase of flight and
// nothing infers it: the pilot says which one they want.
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

	// Requested is the clearance being negotiated; Clearance is the one that
	// was issued. Only one of them is ever in play: issuing a clearance is the
	// end of the request that produced it.
	Requested *Request   `json:"requested,omitempty"`
	Clearance *Clearance `json:"clearance,omitempty"`
	// Departure is the departure procedure the pilot asked for and was given,
	// or their asking for none (D66). It outlives the clearance it went into,
	// because an amendment for a different level is not the pilot changing
	// their mind about how to leave; a new plan or "new flight" forgets it with
	// everything else.
	Departure *DepartureChoice `json:"departure,omitempty"`

	HandedToGround bool `json:"handedToGround,omitempty"`
	// GroundHz is the channel the aircraft was sent to, so only that channel
	// said back is the pilot leaving.
	GroundHz        contract.FrequencyHz `json:"groundHz,omitempty"`
	SquawkConfirmed bool                 `json:"squawkConfirmed,omitempty"`
	SquawkPrompts   uint8                `json:"squawkPrompts,omitempty"`

	// Pending is everything this controller has said that changed something and
	// the radio has not reported on yet. It is how a transmission the aircraft
	// never received is undone: without it only the first clearance could be,
	// and a failed handoff transferred an aircraft that never heard it.
	Pending []Pending `json:"pending,omitempty"`

	// Profile is whose procedure this flight is being worked under, recorded
	// the first time it is chosen. Every later decision follows from it.
	Profile string `json:"profile,omitempty"`

	// AlsoHeard is what the last transmission said besides the act that was
	// answered, and Emergency is whether this aircraft has told this controller
	// something is wrong. Neither changes a clearance; both are things a
	// controller that only ever wrote down one act had no way to know.
	AlsoHeard []string `json:"alsoHeard,omitempty"`
	Emergency bool     `json:"emergency,omitempty"`

	// Callsign is the name this session was established under, PlanFingerprint
	// the plan it was composed against, and LastDecidedAt the last time this
	// controller decided anything. Together they are how Delivery notices that
	// the aircraft in front of it is a different flight from the one it
	// remembers, without needing anybody else to tell it.
	Callsign        string    `json:"callsign,omitempty"`
	PlanFingerprint string    `json:"planFingerprint,omitempty"`
	LastDecidedAt   time.Time `json:"lastDecidedAt"`

	// Asking is the transmission this controller heard, could not place, and
	// stood the pilot by about.
	//
	// The words are kept because the activation that answers them is not the
	// one that heard them: answering reasons, which takes tens of seconds, so
	// the stand-by and the answer are two turns and a controller that forgot
	// the question in between would have stood somebody by for nothing. It is
	// one question and not a queue — a pilot who says a second unplaceable
	// thing has replaced the first rather than added to it.
	Asking *answer.Question `json:"asking,omitempty"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
	LastFieldIssue      string `json:"lastFieldIssue,omitempty"`
}

func initialState() State { return State{SchemaVersion: stateSchema} }

// openRequest is the clearance still being negotiated, if one is.
//
// A request the pilot stopped answering is not one: it is discarded here rather
// than being merged into whatever they say next, because the whole value of
// remembering an answer is that it was an answer to this conversation.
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
	// At is when this controller last decided something for this flight, and
	// PlanFingerprint the plan it was deciding against. Both ride on the turn
	// that already fires rather than on events of their own, because a fact
	// that took a state version of its own would be a fact that stopped every
	// slower turn from committing.
	At time.Time `json:"at"`
	// Empty when no plan was read, which is not the same as a plan that says
	// nothing: the recorded fingerprint is then left alone rather than cleared.
	PlanFingerprint string `json:"planFingerprint,omitempty"`
	// Also is everything else this transmission turned out to be. Only one act
	// is answered; a controller that does not write the rest down has no way to
	// answer them later, and no record that they were said at all.
	Also []string `json:"also,omitempty"`
}

// emergencyDeclared is a pilot saying something is wrong. Distress and urgency
// are kept apart because the book does (7110.65BB 10-1-1 b) and because only
// distress has the right of way over all other air traffic (2-1-4 a).
type emergencyDeclared struct {
	Distress bool   `json:"distress"`
	Problem  string `json:"problem,omitempty"`
}

// poorlyHeard is a transmission the transcriber could barely read, refused
// before it could create or change authority. The confidence travels with it
// because the threshold is a judgement and an operator asking why a pilot was
// refused needs the number that refused them.
type poorlyHeard struct {
	Intent     string  `json:"intent"`
	Confidence float64 `json:"confidence"`
}

// identityUnsettled is the voice and the flight disagreeing about who is
// speaking. Both names travel with it: an operator asking why a pilot was
// refused needs to see the pair that did not match.
type identityUnsettled struct {
	Claimed string `json:"claimed,omitempty"`
	Known   string `json:"known,omitempty"`
	Intent  string `json:"intent"`
}

// questionAsked is the pilot asking about a clearance. Answered records whether
// there was one to answer from, because a question about a clearance nobody has
// been given is a different thing from one this controller could not read.
type questionAsked struct {
	Element  string `json:"element,omitempty"`
	Answered bool   `json:"answered"`
}

// cancelled is the pilot giving a clearance back. Held records whether there
// was one, because cancelling nothing is a different event from cancelling
// something and an operator reading the journal should not have to infer which.
type cancelled struct {
	Held  bool   `json:"held"`
	ID    string `json:"id,omitempty"`
	Rules string `json:"rules,omitempty"`
}

// refused is the pilot saying they cannot accept what was issued. The clearance
// is not withdrawn: this records that they said no and what they said no to.
type refused struct {
	Element string `json:"element,omitempty"`
	Held    bool   `json:"held"`
	ID      string `json:"id,omitempty"`
}

// DepartureChoice is the pilot's own say in how they leave: a published SID by
// its identifier, or none at all. Only a choice this controller granted is
// held; one it refused changes nothing.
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
// not clear out: airborne, or on the ground at an airport that is not this one.
// The distance travels with it because the threshold is a judgement, and an
// operator asking why a pilot was refused needs the number that refused them.
type notDepartingHere struct {
	Placement  string  `json:"placement"`
	Airport    string  `json:"airport,omitempty"`
	DistanceNM float64 `json:"distanceNm,omitempty"`
}

// stripPosted and stripWithdrawn are what became of the public record. Both
// carry the clearance they are about, because a flight can have had several and
// only one of them is on the board. Issue is empty when the store did what was
// asked; a strip that could not be written is why a later position does not
// know about a clearance the pilot heard perfectly well.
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
// reserved it, because the pool could not be reached or is not configured. The
// code is real and the aircraft will squawk it; what is missing is the promise
// that nobody else has it. Reason carries which of the two it was.
type codeUnreserved struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// codeReleased is a code going back to the pool, with why. Issue is set when
// the pool refused it, which leaves a code reserved to a flight that no longer
// holds a clearance until its lease runs out.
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
}

// transmissionFailed is the radio saying it did not arrive. What that undoes
// depends on what the transmission meant, which is why the kind travels with it
// rather than being looked up again later.
type transmissionFailed struct {
	ID     string      `json:"id"`
	Kind   pendingKind `json:"kind"`
	Reason string      `json:"reason,omitempty"`
}

// clearanceVoid is a void time arriving. Departed records the aircraft having
// left before it, which is what the time is for and is not a withdrawal of
// anything.
type clearanceVoid struct {
	ID       string `json:"id"`
	Departed bool   `json:"departed,omitempty"`
}

// redirected is a request this position cannot grant, sent to the one that can.
// Published records how many positions the field publishes for that role, since
// naming one of several is the thing this must not do.
type redirected struct {
	To        string `json:"to"`
	Published int    `json:"published"`
}

// requestAmbiguous is one transmission that wanted two things this controller
// must not choose between. Heard names all of them, so the record says what was
// refused rather than only that something was.
type requestAmbiguous struct {
	Reason string   `json:"reason"`
	Heard  []string `json:"heard,omitempty"`
}
type requestNoted struct {
	Request Request `json:"request"`
}

// flightSessionEnded is this controller retiring what it knew about an aircraft
// because it is no longer about the flight in front of it.
type flightSessionEnded struct {
	Reason string `json:"reason"`
	// Callsign and Profile are what was being retired, so the journal shows
	// what was lost rather than only that something was.
	Callsign string `json:"callsign,omitempty"`
	Profile  string `json:"profile,omitempty"`
}

// profileSelected records whose procedure this position is being worked to, and
// whether the field actually said so. Country travels with it because an
// unrecognised value is the interesting case and the raw text is the evidence.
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
// records this controller giving up asking: the clearance stands and the
// readback is not complete, which is a state nothing downstream may read as an
// accepted clearance.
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
		// The name this session was established under, so a different one
		// later is visible as a different flight rather than as the same one
		// answering to something else.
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
		// The reducer resets the same way the handler decided against: the
		// schema is a fact about the record, and everything else was about a
		// flight that is over.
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
		// The negotiation is over. Everything the pilot said on the way to this
		// clearance is now in the clearance.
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
			ID: payload.ID, Kind: payload.Kind, At: payload.At, Previous: payload.Previous,
		})

	case eventClearanceVoid:
		payload, err := contract.DecodeEvent[clearanceVoid](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID && !payload.Departed {
			// Marked, not deleted. Everything the clearance says is still what
			// the aircraft is cleared to do; what it has lost is authority to
			// go and do it.
			s.Clearance.Void = true
		}

	case eventTransmissionFailed:
		payload, err := contract.DecodeEvent[transmissionFailed](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		// Settled first, so a result that arrives twice compensates once: the
		// second finds nothing pending and does nothing.
		if entry, found := s.settled(payload.ID); found {
			s.compensate(entry)
		}

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleDelivery, event)
		if err != nil {
			return err
		}
		s.settled(payload.ID)
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.Heard = true
			s.Clearance.Reminders = 0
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
			// The pilot never heard it, so they were never cleared. Everything
			// Delivery believed because of it goes with it.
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
		// Counted and never reset while this clearance stands, so an aircraft
		// squawking the wrong code cannot be asked about it on every report.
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
