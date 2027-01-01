package tower

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Tower's private vocabulary. Every one of these is namespaced to this role
// because no other controller may decode this state, and the runtime refuses an
// outcome carrying somebody else's event.
const (
	eventContactEstablished    = "tower.contact_established"
	eventFlightSessionEnded    = "tower.flight_session_ended"
	eventFacilityWorked        = "tower.facility_worked"
	eventPilotTurnObserved     = "tower.pilot_turn_observed"
	eventTurnUnplaced          = "tower.turn_unplaced"
	eventQuestionAnswered      = "tower.question_answered"
	eventQuestionElsewhere     = "tower.question_elsewhere"
	eventQuestionUnanswered    = "tower.question_unanswered"
	eventQuestionRetired       = "tower.question_retired"
	eventQuestionDeferred      = "tower.question_deferred"
	eventQuestionPrepared      = "tower.question_prepared"
	eventClearanceIssued       = "tower.clearance_issued"
	eventTransmissionConfirmed = "tower.transmission_confirmed"
	eventClearanceWithdrawn    = "tower.clearance_withdrawn"
	eventReadbackRejected      = "tower.readback_rejected"
	eventReadbackOverdue       = "tower.readback_overdue"
	eventRunwayHeld            = "tower.runway_held"
	eventRunwayReleased        = "tower.runway_released"
	eventRunwayRefused         = "tower.runway_refused"
	eventDepartureHeldShort    = "tower.departure_held_short"
	eventHoldShortReadBack     = "tower.hold_short_read_back"
	eventArrivalContinuing     = "tower.arrival_continuing"
	eventExpectedRunway        = "tower.expected_runway"
	eventCrossingExpected      = "tower.crossing_expected"
	eventCrossingIssued        = "tower.crossing_issued"
	eventCrossingStarted       = "tower.crossing_started"
	eventCrossingRounding      = "tower.crossing_rounding"
	eventCrossingHeld          = "tower.crossing_held"
	eventCrossingWaiting       = "tower.crossing_waiting"
	eventCrossingTurn          = "tower.crossing_turn"
	eventCrossingWithdrawn     = "tower.crossing_withdrawn"
	eventCrossingRenewed       = "tower.crossing_renewed"
	eventCrossingCancelled     = "tower.crossing_cancelled"
	eventCancellationHeard     = "tower.crossing_cancellation_heard"
	eventCancellationUnheard   = "tower.crossing_cancellation_unheard"
	eventCancellationReadBack  = "tower.crossing_cancellation_read_back"
	eventGoAroundIssued        = "tower.go_around_issued"
	eventEmergencyDeclared     = "tower.emergency_declared"
	eventGaveWay               = "tower.gave_way"
	eventGaveWayReadBack       = "tower.gave_way_read_back"
	eventHoldBeside            = "tower.hold_short_beside"
	eventHoldBesideReadBack    = "tower.hold_short_beside_read_back"
	eventHoldBesideUnheard     = "tower.hold_short_beside_unheard"
	eventHoldBesideHeard       = "tower.hold_short_beside_heard"
	eventHoldBesideAsked       = "tower.hold_short_beside_asked"
	eventGoAroundAcknowledged  = "tower.go_around_acknowledged"
	eventGoAroundSeen          = "tower.go_around_seen"
	eventArrivalOnFinal        = "tower.arrival_on_final"
	eventRolledOut             = "tower.arrival_on_the_runway"
	eventTurnedOff             = "tower.arrival_past_the_hold_line"
	eventHandedOff             = "tower.handed_off"
	eventHandoffTaken          = "tower.handoff_taken"
	eventFieldUnavailable      = "tower.field_unavailable"
	eventCoordinationSeen      = "tower.coordination_received"
	eventDeliveryRecorded      = "tower.delivery_recorded"
	eventTerrainAlert          = "tower.terrain_alert"
	eventTerrainUnheard        = "tower.terrain_alert_unheard"
	eventTerrainAnswered       = "tower.terrain_alert_answered"
	eventTerrainCleared        = "tower.terrain_cleared"
)

// HeldShort is the runway a departure was held short of.
type HeldShort struct {
	Runway   string `json:"runway"`
	Pavement string `json:"pavement"`
	// ReadBack is the pilot having said the hold short back.
	ReadBack bool `json:"readBack,omitempty"`
	// Cancelled is the clearance taken back from it, until it is cleared again.
	Cancelled *CancelledDeparture `json:"cancelled,omitempty"`
}

// Continuing is an arrival this position told to continue because the runway
// was not available, and owes a landing clearance.
type Continuing struct {
	Runway   string        `json:"runway"`
	Pavement string        `json:"pavement"`
	Kind     ClearanceKind `json:"kind,omitempty"`
}

type arrivalContinuing struct {
	Continuing Continuing `json:"continuing"`
}

type departureHeldShort struct {
	Runway   string `json:"runway"`
	Pavement string `json:"pavement"`
	Reason   string `json:"reason,omitempty"`
}

// ClearanceKind is what Tower authorized an aircraft to do with the runway.
type ClearanceKind string

const (
	ClearanceTakeoff    ClearanceKind = "takeoff"
	ClearanceLanding    ClearanceKind = "landing"
	ClearanceOption     ClearanceKind = "option"
	ClearanceTouchAndGo ClearanceKind = "touch_and_go"
	// ClearanceLineUp is line up and wait (FAA JO 7110.65 3-9-4): on the
	// runway and not cleared to roll. It holds no pavement; the takeoff
	// clearance that follows it does.
	ClearanceLineUp ClearanceKind = "line_up_and_wait"
)

// Arrival reports whether this clearance ends with an aircraft arriving at the
// runway rather than leaving it. The option and a touch and go are arrivals
// that may become departures again, which is why they are their own kinds.
func (k ClearanceKind) Arrival() bool {
	return k == ClearanceLanding || k == ClearanceOption || k == ClearanceTouchAndGo
}

// Purposes a runway is held for. They travel with the hold so a refusal can say
// what the pavement is busy with.
const (
	purposeDeparture = "departure"
	purposeArrival   = "arrival"
	purposeCrossing  = "crossing"
	// purposeLineUp is the place on the runway a departure waits in
	// (contract.LineUpSpot), never the pavement.
	purposeLineUp = "line_up"
)

// Clearance is what Tower told one aircraft it may do, and how sure it is that
// the aircraft received it.
//
// Heard is the aircraft's own delivery report; ReadBack is the pilot repeating
// the clearance correctly. They are separate because a clearance that never
// played must be withdrawn and its runway released.
type Clearance struct {
	ID   string        `json:"id"`
	Kind ClearanceKind `json:"kind"`
	// Runway is the end as it was spoken; Pavement is the whole runway, which
	// is what the authority is held on.
	Runway   string `json:"runway"`
	Pavement string `json:"pavement"`
	// Phrase is exactly what went out, so a correction or a repeat is the same
	// clearance rather than a new one built from state that has moved.
	contract.Phrase
	// Initial is the heading a takeoff clearance assigned, where it assigned
	// one, so the departure's course is a fact rather than words to re-read.
	Initial   initialHeading `json:"initial"`
	Heard     bool           `json:"heard,omitempty"`
	ReadBack  bool           `json:"readBack,omitempty"`
	Reminders uint8          `json:"reminders,omitempty"`
	// Overdue is how many readback windows have closed since it was heard. It is
	// Reminders where the channel was free to say them.
	Overdue uint8 `json:"overdue,omitempty"`
	// SaidAt is when it was decided. Without a result by resultDue after that it
	// is not known whether the pilot heard it (result_overdue.go). Zero once they
	// have, as OwedSince is (forgetWhenHeard).
	SaidAt time.Time `json:"saidAt,omitzero"`
	// OwedSince is when it was first decided, and Repeats how often it was said
	// again because nothing said it was heard, counted up to maxRepeatsShort.
	OwedSince time.Time `json:"owedSince,omitzero"`
	Repeats   uint8     `json:"repeats,omitempty"`
	// Asked is the last transmission that said it again to a pilot who asked,
	// after ID and before anything said it was heard.
	Asked string `json:"asked,omitempty"`
	// Earlier is the other transmissions it was said in, as many as are still
	// remembered (transmissionsRemembered). One missing here is not known to have
	// been unheard.
	Earlier []string `json:"earlier,omitempty"`
	// Unresolved is that without waiting for resultDue: it was not said this time.
	Unresolved bool `json:"unresolved,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (c *Clearance) awaited() string {
	if c == nil || c.ReadBack {
		return ""
	}
	return c.ID
}

// Unheard is a clearance onto a runway that the pilot never heard.
type Unheard struct {
	Kind     ClearanceKind `json:"kind,omitempty"`
	Runway   string        `json:"runway"`
	Crossing bool          `json:"crossing,omitempty"`
}

// State is private to Tower. No other controller may import or decode it.
type State struct {
	SchemaVersion uint16 `json:"schemaVersion"`
	// Facility is the airport this record is about. A flight keeps one ID for
	// the whole journey, so the tower it left and the tower it lands at share
	// this record unless it says which field it belongs to.
	Facility string `json:"facility,omitempty"`
	// Unheard is the runway clearance this position took back because it never
	// played in the cockpit. The pilot's "say again" is a request for it, and
	// it is decided again rather than recited, because the runway has been
	// given back.
	Unheard *Unheard `json:"unheard,omitempty"`
	// Asking is the transmission this controller heard, could not place, and
	// stood the pilot by about. The words are kept because a later activation
	// answers them.
	Asking             *answer.Question `json:"asking,omitempty"`
	ContactEstablished bool             `json:"contactEstablished"`
	// Release is the departure release this position asked the radar seat
	// for, and whether it was given.
	Release    *Release `json:"release,omitempty"`
	PilotTurns uint64   `json:"pilotTurns"`
	LastIntent string   `json:"lastIntent,omitempty"`
	// AlsoHeard is what the last transmission said besides the act that was
	// answered.
	AlsoHeard []string `json:"alsoHeard,omitempty"`

	Clearance *Clearance `json:"clearance,omitempty"`
	// Reminding is the last reminder about the clearance, until word of it comes
	// (reminder.go).
	Reminding *Reminder `json:"reminding,omitempty"`
	// Standing is a departure that has heard its takeoff clearance and stands there
	// (departure_standing.go).
	Standing *Standing `json:"standing,omitempty"`

	// HoldsPavement is the runway this flight has been given, and HoldPurpose
	// is what it was given for. It is kept apart from the clearance because a
	// crossing holds a runway too, and a landing clearance can stand after the
	// runway has gone back.
	HoldsPavement string `json:"holdsPavement,omitempty"`
	HoldPurpose   string `json:"holdPurpose,omitempty"`

	// Crossing is the runway this aircraft was lent to Tower to get across.
	// With one, the aircraft goes back to Ground afterwards.
	Crossing *Crossing `json:"crossing,omitempty"`

	// ExpectedRunway is the runway the aircraft departs from or lands on, as
	// handed over by Ground or Approach or named by the pilot, so a pilot who
	// checks in without naming one is not asked.
	ExpectedRunway string `json:"expectedRunway,omitempty"`
	// ExpectedIntersection is the intersection departure the pilot asked
	// Ground for on ExpectedRunway. Empty is a full-length departure, and then
	// no intersection is said.
	ExpectedIntersection string `json:"expectedIntersection,omitempty"`
	// ExpectedApproach is the approach the arrival Approach handed over was
	// cleared for, which decides what it flies if it goes around.
	ExpectedApproach string `json:"expectedApproach,omitempty"`

	GoAroundIssued bool `json:"goAroundIssued,omitempty"`
	// Emergency is the emergency this aircraft is in, once declared.
	Emergency *Emergency `json:"emergency,omitempty"`
	// GaveWay is the instruction that took this aircraft off a runway an
	// aircraft in distress needed. It is kept so its readback can be checked.
	GaveWay *GaveWay `json:"gaveWay,omitempty"`
	// Beside is the hold short an arrival was given for the runway next to its own
	// (hold_beside.go).
	Beside *HoldBeside `json:"beside,omitempty"`
	// GoAroundAcknowledged is the pilot having said "going around" after this
	// position sent them around. Until then that is the call expected of
	// them, not another inbound report.
	GoAroundAcknowledged bool `json:"goAroundAcknowledged,omitempty"`
	// WentAroundFrom is the runway this position sent the aircraft around from.
	// A pilot who lands anyway is still on it, and still this position's to
	// send to Ground once clear.
	WentAroundFrom string `json:"wentAroundFrom,omitempty"`
	// OnFinal is the runway this arrival has been seen on the final to, until
	// that approach is over.
	OnFinal string `json:"onFinal,omitempty"`
	// OnThePavement is an arrival seen on the ground on its runway. Until then,
	// being on the ground away from the runway means it has landed short of it,
	// not turned off it.
	OnThePavement bool `json:"onThePavement,omitempty"`
	// TurningOff is the runway of an arrival that is clear of it and has given it back, until
	// it is past the hold line and sent to Ground (turning_off.go).
	TurningOff string `json:"turningOff,omitempty"`
	HandedTo   string `json:"handedTo,omitempty"`
	// HeldShort is a departure this position told to hold short and owes a
	// takeoff: it is worked from here as the runway clears, without the pilot
	// having to ask again.
	HeldShort *HeldShort `json:"heldShort,omitempty"`
	// Continuing is an arrival told to continue, owed its landing clearance
	// as soon as the runway is free.
	Continuing *Continuing `json:"continuing,omitempty"`
	// Handoff is the contact instruction that handed the aircraft on.
	Handoff string `json:"handoff,omitempty"`
	// HandoffSaid is Handoff in every other language.
	HandoffSaid map[contract.Language]string `json:"handoffSaid,omitempty"`
	// HandedToHz is the channel the handoff named, which the cockpit offers
	// as one press to tune.
	HandedToHz contract.FrequencyHz `json:"handedToHz,omitempty"`
	// GroundCall is a "contact Ground" until the pilot is known to have heard it
	// (ground_call.go).
	GroundCall *GroundCall `json:"groundCall,omitempty"`

	// TerrainAlert is the alert this aircraft was given for the ground, until
	// it is clear of it.
	TerrainAlert *TerrainAlert `json:"terrainAlert,omitempty"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
	LastFieldIssue      string `json:"lastFieldIssue,omitempty"`
}

func initialState() State { return State{SchemaVersion: stateSchema} }

func encodeState(state State) json.RawMessage { return contract.EncodeState(contract.RoleTower, state) }

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleTower, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

type contactEstablished struct {
	Callsign string `json:"callsign"`
}
type pilotTurnObserved = contract.TurnObserved
type clearanceIssued struct {
	Clearance Clearance `json:"clearance"`
}
type transmissionConfirmed struct {
	ID       string `json:"id"`
	ReadBack bool   `json:"readBack,omitempty"`
}
type clearanceWithdrawn struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}
type readbackRejected struct {
	ID       string `json:"id"`
	Expected string `json:"expected,omitempty"`
	Heard    string `json:"heard,omitempty"`
}
type readbackOverdue struct {
	ID string `json:"id"`
}
type runwayHeld struct {
	Pavement string `json:"pavement"`
	Purpose  string `json:"purpose"`
}
type runwayReleased struct {
	Pavement string `json:"pavement"`
	Reason   string `json:"reason"`
}
type runwayRefused struct {
	Pavement string `json:"pavement"`
	Reason   string `json:"reason"`
	HeldBy   string `json:"heldBy,omitempty"`
}

// crossingHeld is a crossing asked for and refused: the aircraft is at the
// line, told to hold short, and owed the crossing when the runway is free.
type crossingHeld struct {
	Runway string `json:"runway"`
	Reason string `json:"reason"`
	// At is where the aircraft was.
	At *place `json:"at,omitempty"`
}
type expectedRunway struct {
	Runway string `json:"runway"`
	// Intersection is where on it the departure was asked for, or empty for
	// the full length.
	Intersection string `json:"intersection,omitempty"`
	// Approach is the approach Approach cleared the arrival for, where it
	// said: "ils", "rnav", "visual".
	Approach string `json:"approach,omitempty"`
}
type goAroundIssued struct {
	Runway string `json:"runway"`
	Reason string `json:"reason"`
	// Traffic is what was on the pavement, when the picture named it, so an
	// operator can explain the go-around afterwards.
	Traffic string `json:"traffic,omitempty"`
}

// goAroundSeen is an arrival this position was landing seen going around
// without a word: over the threshold and climbing away from it.
type goAroundSeen struct {
	Runway string `json:"runway"`
	// HeightFt is how high above the field it was when it was seen.
	HeightFt int `json:"heightFt,omitempty"`
}
type handedOff struct {
	// ID is the transmission that said so and At when, empty where nothing was said.
	ID          string               `json:"id,omitempty"`
	At          time.Time            `json:"at,omitzero"`
	To          contract.Role        `json:"to"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
	// Words are the instruction as it was said, so it can be said again.
	Words string                       `json:"words,omitempty"`
	Said  map[contract.Language]string `json:"said,omitempty"`
}

// handoffTaken is this position taking back an aircraft it had handed on:
// Ground sending it here again after a crossing, or Approach after a go-around.
type handoffTaken struct {
	From contract.Role `json:"from"`
}
type fieldUnavailable struct {
	Airport string `json:"airport,omitempty"`
	Reason  string `json:"reason"`
}
type coordinationSeen struct {
	Kind string `json:"kind"`
}
type deliveryRecorded = contract.DeliveryRecorded

// flightSessionEnded carries nothing: which session ended is on the input.
type flightSessionEnded struct{}

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	if handled, err := s.applyWay(event); handled {
		return err
	}
	if handled, err := s.applyStopped(event); handled {
		return err
	}
	if handled, err := s.applyRelease(event); handled {
		return err
	}
	if handled, err := s.applyDepartureCancelled(event); handled {
		return err
	}
	if handled, err := s.applyStanding(event); handled {
		return err
	}
	switch event.Kind {
	case eventFacilityWorked:
		payload, err := contract.DecodeEvent[facilityWorked](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Facility != "" && s.Facility != payload.Facility {
			// Another airport's tower. Everything remembered was about the
			// field the aircraft left.
			*s = State{SchemaVersion: s.SchemaVersion}
		}
		s.Facility = payload.Facility

	case eventFlightSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleTower, event); err != nil {
			return err
		}
		// A new session is a different journey, so all of the state goes.
		// Clearing chosen fields would miss any added later.
		*s = State{SchemaVersion: s.SchemaVersion}

	case eventContactEstablished:
		if _, err := contract.DecodeEvent[contactEstablished](contract.RoleTower, event); err != nil {
			return err
		}
		s.ContactEstablished = true

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		s.AlsoHeard = payload.Also

	case eventArrivalContinuing:
		payload, err := contract.DecodeEvent[arrivalContinuing](contract.RoleTower, event)
		if err != nil {
			return err
		}
		continuing := payload.Continuing
		s.Continuing = &continuing

	case eventDepartureHeldShort:
		payload, err := contract.DecodeEvent[departureHeldShort](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.heldShortAgain(payload)

	case eventGaveWay:
		payload, err := contract.DecodeEvent[GaveWay](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.GaveWay = &payload

	case eventGaveWayReadBack:
		if s.GaveWay != nil {
			s.GaveWay.ReadBack = true
		}

	case eventHoldBeside:
		payload, err := contract.DecodeEvent[HoldBeside](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.Beside = &payload

	case eventHoldBesideReadBack:
		if s.Beside != nil {
			s.Beside.ReadBack = true
		}

	case eventHoldBesideHeard:
		payload, err := contract.DecodeEvent[besideHeard](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Beside != nil {
			s.Beside.HeardAt, s.Beside.Turns = payload.At, payload.Turns
		}

	case eventHoldBesideAsked:
		if s.Beside != nil {
			s.Beside.Asked = true
		}

	case eventHoldBesideUnheard:
		s.Beside = nil

	case eventHoldShortReadBack:
		if s.HeldShort != nil {
			s.HeldShort.ReadBack = true
		}

	case eventClearanceIssued:
		payload, err := contract.DecodeEvent[clearanceIssued](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.HeldShort = nil
		s.Continuing = nil
		s.Unheard = nil
		s.GaveWay = nil
		s.Beside = nil
		clearance := payload.Clearance
		s.Clearance = &clearance
		s.GoAroundIssued = false
		s.WentAroundFrom = ""
		s.GoAroundAcknowledged = false
		s.HandedTo, s.HandedToHz, s.GroundCall = "", 0, nil
		// A clearance onto a runway is what the aircraft is doing now, and its
		// readback must not be checked against a finished crossing.
		s.Crossing = nil

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			if !s.Clearance.Heard {
				// One said twice can be heard twice (Clearance.Earlier). The
				// reminders are counted from the first time.
				s.Clearance.Reminders, s.Clearance.Overdue = 0, 0
			}
			s.Clearance.Heard = true
			if payload.ReadBack {
				s.Clearance.ReadBack = true
			}
		}
		if s.Crossing != nil && s.Crossing.Issued == payload.ID {
			s.Crossing.Heard = true
			if payload.ReadBack {
				s.Crossing.ReadBack = true
			}
		}

	case eventClearanceWithdrawn:
		payload, err := contract.DecodeEvent[clearanceWithdrawn](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			// Kept so a "say again" can be decided again, except where the
			// pilot reported going around.
			if payload.Reason != "pilot_went_around" {
				s.Unheard = &Unheard{Kind: s.Clearance.Kind, Runway: s.Clearance.Runway}
			}
			s.Clearance = nil
		}

	case eventClearanceUnresolved:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.Unresolved = true
		}

	case eventClearanceRepeated:
		payload, err := contract.DecodeEvent[clearanceRepeated](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.askedAgain(payload)
		}

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleTower, event); err != nil {
			return err
		}

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.Overdue++
		}

	case eventReminderDecided:
		payload, err := contract.DecodeEvent[Reminder](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.Reminding = &payload
		if s.Clearance != nil && s.Clearance.ID == payload.For {
			s.Clearance.Reminders++
		}

	case eventReminderSettled:
		payload, err := contract.DecodeEvent[reminderSettled](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.reminderSettled(payload)

	case eventRunwayHeld:
		payload, err := contract.DecodeEvent[runwayHeld](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.HoldsPavement = payload.Pavement
		s.HoldPurpose = payload.Purpose
		s.OnThePavement, s.TurningOff = false, ""

	case eventRunwayReleased:
		payload, err := contract.DecodeEvent[runwayReleased](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.HoldsPavement == payload.Pavement {
			s.HoldsPavement = ""
			s.HoldPurpose = ""
		}
		if payload.Reason == reasonClearOfRunway {
			s.TurningOff = payload.Pavement
		}
		if cancelled := s.HeldShort.cancelled(); cancelled != nil && (payload.Reason == reasonDepartureCancelled || cancelled.DidNotGo) {
			cancelled.Returned = true
		}
		if payload.Reason == reasonCrossingComplete {
			// Across and off the pavement: the crossing is over. Kept, it would
			// answer the aircraft's next request with the finished crossing.
			s.Crossing = nil
		}

	case eventRunwayRefused:
		if _, err := contract.DecodeEvent[runwayRefused](contract.RoleTower, event); err != nil {
			return err
		}

	case eventCrossingExpected:
		payload, err := contract.DecodeEvent[crossingExpected](contract.RoleTower, event)
		if err != nil {
			return err
		}
		lent := Crossing{
			Runway: payload.Runway, Destination: payload.Destination,
			Intersection: payload.Intersection, Lender: payload.Lender,
			AnotherCrossing: payload.AnotherCrossing, Passing: payload.Passing,
		}
		if s.Crossing != nil && s.HoldsPavement != "" && s.HoldPurpose == purposeCrossing &&
			samePavement(s.Crossing.Runway, lent.Runway) {
			// Sent here again with the runway still held for it. What it was told
			// stands, and so does what it has not heard.
			standing := *s.Crossing
			standing.Destination, standing.Intersection, standing.Lender = lent.Destination, lent.Intersection, lent.Lender
			standing.AnotherCrossing, standing.Passing = lent.AnotherCrossing, lent.Passing
			lent = standing
		}
		s.Crossing = &lent

	case eventCrossingIssued:
		payload, err := contract.DecodeEvent[crossingIssued](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.Unheard = nil
		if s.Crossing != nil {
			// Asked for again before a cancellation was heard, the crossing it took
			// back still stands for the pilot, whether or not this one plays.
			cancelled := s.Crossing.Cancelled
			s.Crossing.Heard = cancelled != nil && cancelled.ClearanceHeard && !cancelled.Heard
			s.Crossing.Awaiting, s.Crossing.SaidAt = append(s.Crossing.Awaiting, payload.ID), payload.SaidAt
			s.Crossing.Issued = payload.ID
			s.Crossing.IssuedMeters = payload.Meters
			s.Crossing.IssuedSide = payload.Side
			s.Crossing.IssuedPastEnd, s.Crossing.Rounding = payload.PastEnd, false
			s.Crossing.IssuedAt = payload.At
			s.Crossing.Phrase = payload.Phrase
			s.Crossing.HoldShort = payload.HoldShort
			s.Crossing.HoldUntil, s.Crossing.Renewed, s.Crossing.Cancelled = payload.HoldUntil, false, nil
			s.Crossing.RefusedAt, s.Crossing.TurnUntil, s.Crossing.WayRefusedAt = time.Time{}, time.Time{}, time.Time{}
		}
		// Clearing an aircraft across a runway is working it. A hand-back still
		// recorded from before would otherwise stop the aircraft being sent to
		// Ground when the crossing ends.
		s.HandedTo, s.HandedToHz, s.GroundCall = "", 0, nil

	case eventCrossingHeld:
		payload, err := contract.DecodeEvent[crossingHeld](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.Held = true
			s.Crossing.HeldAt = payload.At
		}

	case eventCrossingWaiting:
		payload, err := contract.DecodeEvent[crossingWaiting](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.RefusedAt, s.Crossing.TurnUntil = payload.Since, time.Time{}
		}

	case eventCrossingTurn:
		payload, err := contract.DecodeEvent[crossingTurn](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.TurnUntil = payload.Until
			if standing := s.Crossing.Way; standing != nil {
				way := *standing
				way.WantedSince = time.Time{}
				s.Crossing.Way = &way
			}
		}

	case eventCrossingStarted:
		payload, err := contract.DecodeEvent[crossingStarted](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.Started = true
			if s.Crossing.IssuedSide == 0 {
				s.Crossing.IssuedSide = payload.Side
			}
			s.Crossing.Cancelled = nil
		}

	case eventCrossingRenewed:
		payload, err := contract.DecodeEvent[crossingRenewed](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.HoldUntil = payload.HoldUntil
			s.Crossing.Renewed = s.Crossing.Renewed || !payload.Free
		}

	case eventCrossingCancelled:
		payload, err := contract.DecodeEvent[crossingCancelled](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			// Back to a crossing asked for and held, which is given again.
			// Where it was cleared from and what it was to hold short of beyond
			// stay: one that goes all the same is followed by them.
			s.Crossing.Issued, s.Crossing.Phrase = "", contract.Phrase{}
			s.Crossing.Heard, s.Crossing.ReadBack, s.Crossing.Held = false, false, true
			s.Crossing.HoldUntil = payload.HoldUntil
			s.Crossing.Cancelled = &payload.Cancelled
			if payload.At != nil {
				s.Crossing.HeldAt = payload.At
			}
		}

	case eventCancellationHeard, eventCancellationUnheard, eventCancellationReadBack:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil && s.Crossing.Cancelled != nil && s.Crossing.Cancelled.saidBy(payload.ID) {
			cancelled := s.Crossing.Cancelled
			cancelled.result(payload.ID, event.Kind != eventCancellationUnheard)
			cancelled.ReadBack = cancelled.ReadBack || event.Kind == eventCancellationReadBack
		}

	case eventCrossingRepeated:
		payload, err := contract.DecodeEvent[crossingRepeated](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.Awaiting = append(s.Crossing.Awaiting, payload.ID)
		}

	case eventCrossingResult:
		payload, err := contract.DecodeEvent[crossingResult](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.result(payload.ID, payload.Played)
		}

	case eventCrossingRounding:
		if _, err := contract.DecodeEvent[crossingRounding](contract.RoleTower, event); err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.Rounding = true
		}

	case eventCrossingWithdrawn:
		if _, err := contract.DecodeEvent[crossingWithdrawn](contract.RoleTower, event); err != nil {
			return err
		}
		// The clearance is gone and the expectation is not: the aircraft is
		// still here to cross. The issued transmission must go, or this
		// position would believe it had already said the words.
		if s.Crossing != nil {
			s.Unheard = &Unheard{Runway: s.Crossing.Runway, Crossing: true}
			s.Crossing.Issued = ""
			s.Crossing.Text = ""
		}

	case eventExpectedRunway:
		payload, err := contract.DecodeEvent[expectedRunway](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.ExpectedRunway = payload.Runway
		s.ExpectedIntersection = payload.Intersection
		if payload.Approach != "" {
			s.ExpectedApproach = payload.Approach
		}

	case eventEmergencyDeclared:
		payload, err := contract.DecodeEvent[emergencyDeclared](contract.RoleTower, event)
		if err != nil {
			return err
		}
		emergency := payload.Emergency
		s.Emergency = &emergency

	case eventGoAroundIssued:
		payload, err := contract.DecodeEvent[goAroundIssued](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.WentAroundFrom = payload.Runway
		// The approach it was issued against is over, and the aircraft is not
		// landing on this clearance.
		s.GoAroundIssued = true
		s.OnFinal = ""
		s.Continuing = nil
		s.Clearance = nil
		s.GoAroundAcknowledged = false

	case eventGoAroundSeen:
		payload, err := contract.DecodeEvent[goAroundSeen](contract.RoleTower, event)
		if err != nil {
			return err
		}
		// As if this position had sent it around and been told "going around":
		// the approach is over, nothing is owed, and a pilot who lands after
		// all is still on this position's runway.
		s.WentAroundFrom = payload.Runway
		s.GoAroundIssued, s.GoAroundAcknowledged = true, true
		s.OnFinal = ""
		s.Continuing = nil
		s.Clearance = nil

	case eventTerrainAlert:
		payload, err := contract.DecodeEvent[terrainAlerted](contract.RoleTower, event)
		if err != nil {
			return err
		}
		alert := payload.Alert
		s.TerrainAlert = &alert

	case eventTerrainUnheard:
		if s.TerrainAlert != nil {
			s.TerrainAlert.Unheard = true
		}

	case eventTerrainAnswered:
		if s.TerrainAlert != nil {
			s.TerrainAlert.Answered = true
		}

	case eventTerrainCleared:
		s.TerrainAlert = nil

	case eventArrivalOnFinal:
		payload, err := contract.DecodeEvent[arrivalOnFinal](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.OnFinal = payload.Runway

	case eventRolledOut:
		s.OnThePavement = true

	case eventTurnedOff:
		s.TurningOff = ""

	case eventGoAroundAcknowledged:
		// The pilot has made the call Tower's go-around asked for.
		s.GoAroundAcknowledged = true

	case eventHandoffTaken:
		payload, err := contract.DecodeEvent[handoffTaken](contract.RoleTower, event)
		if err != nil {
			return err
		}
		// The aircraft is this position's again, so the earlier hand-off is
		// over.
		s.HandedTo, s.HandedToHz, s.GroundCall = "", 0, nil
		if payload.From == contract.RoleApproach {
			// On another approach. The go-around that ended the last one says
			// nothing about this one, which may need its own.
			s.GoAroundIssued, s.GoAroundAcknowledged, s.WentAroundFrom = false, false, ""
		}

	case eventHandedOff:
		payload, err := contract.DecodeEvent[handedOff](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.HeldShort = nil
		s.Continuing = nil
		s.OnFinal = ""
		s.TurningOff = ""
		s.Unheard = nil
		s.HandedTo = string(payload.To)
		s.Handoff, s.HandoffSaid = payload.Words, payload.Said
		s.HandedToHz = payload.FrequencyHz
		s.GroundCall = groundCalled(payload)
		s.Clearance = nil
		// Handed on, the aircraft is not being crossed any more. A crossing
		// left on record unread back would have later readbacks checked against
		// it.
		s.Crossing = nil

	case eventGroundCallRepeated:
		payload, err := contract.DecodeEvent[groundCallRepeated](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.groundCallRepeated(payload)

	case eventGroundCallSettled:
		payload, err := contract.DecodeEvent[groundCallSettled](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.groundCallSettled(payload)

	case eventFieldUnavailable:
		payload, err := contract.DecodeEvent[fieldUnavailable](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.LastFieldIssue = payload.Reason

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure = ""
		} else {
			s.LastDeliveryFailure = payload.Reason
		}

	default:
		return fmt.Errorf("tower: cannot reduce foreign or unknown event %q", event.Kind)
	}
	s.forgetWhenHeard()
	return nil
}

// forgetWhenHeard drops when a clearance or crossing was said once the pilot has
// heard it. It only tells how long a missing result has been waited for. One said
// again brings its own time.
func (s *State) forgetWhenHeard() {
	if s.Clearance != nil && s.Clearance.Heard {
		s.Clearance.SaidAt, s.Clearance.OwedSince = time.Time{}, time.Time{}
	}
	if s.Crossing != nil && s.Crossing.Heard {
		s.Crossing.SaidAt = time.Time{}
	}
	if s.Standing != nil && (s.Clearance == nil || s.Clearance.ID != s.Standing.For) {
		s.Standing = nil
	}
}

// Crossing is an aircraft Ground lent this position to put over a runway. It is
// neither a clearance nor authority: the pavement is taken from
// contract.Runways like any other, and the clearance is a transmission of its
// own. It records that the aircraft is here to cross rather than to depart, and
// that Ground expects it back.
type Crossing struct {
	// Intersection is the intersection departure the pilot asked Ground for
	// at Destination, carried so a crossing that ends at the departure runway
	// clears the takeoff from it.
	Intersection string `json:"intersection,omitempty"`
	Runway       string `json:"runway"`
	// Destination is where Ground's taxi was going: a runway end or a stand, by
	// its published name. runwayTaxiedTo tells them apart.
	Destination string `json:"destination,omitempty"`
	// AnotherCrossing is whether Ground's route goes over another runway before
	// it gets there, or nil where Ground did not say.
	AnotherCrossing *bool `json:"anotherCrossing,omitempty"`
	// Passing is set for an aircraft that only goes past this runway's hold line,
	// and is the last such line on its way (passing.go).
	Passing *place `json:"passing,omitempty"`
	// Lender is the Ground position that handed the aircraft over to be
	// crossed, and the one it goes back to. The far side of a runway can be
	// another Ground sector's, and that sector has no taxi for the aircraft.
	Lender string `json:"lender,omitempty"`
	// HoldShort is the runway the clearance said to hold short of beyond this
	// one: the departure runway, close enough on the other side that the
	// aircraft stays here to depart rather than going back to Ground.
	HoldShort string `json:"holdShort,omitempty"`
	// Issued is the transmission that put them across, empty until the words
	// have actually gone out.
	Issued string `json:"issued,omitempty"`
	// Awaiting is every transmission of the crossing without a result yet, and SaidAt
	// when it was given, until it has been heard (crossing_heard.go).
	Awaiting []string  `json:"awaiting,omitempty"`
	SaidAt   time.Time `json:"saidAt,omitzero"`
	// IssuedMeters is how far from the runway the aircraft was when it was
	// cleared across. Zero means it was not recorded.
	IssuedMeters float64 `json:"issuedMeters,omitempty"`
	// IssuedSide is the side of the runway it was cleared from, so that being
	// across is being on the other one. Zero means it is not known.
	IssuedSide int `json:"issuedSide,omitempty"`
	// IssuedPastEnd is whether it was cleared from beyond an end of the runway.
	IssuedPastEnd bool `json:"issuedPastEnd,omitempty"`
	// IssuedAt is where it was cleared from. An aircraft that is somewhere else has
	// started, whether or not it was seen on the way. Nil means it is not known.
	IssuedAt *place `json:"issuedAt,omitempty"`
	// HeldAt is where it was when it was last told to hold short instead.
	HeldAt *place `json:"heldAt,omitempty"`
	contract.Phrase
	// Held records that the crossing was asked for and refused. The aircraft is
	// holding short on this frequency, and Tower gives the crossing when the
	// runway is free without being asked again (FAA JO 7110.65 3-7-2).
	Held bool `json:"held,omitempty"`
	// RefusedAt is when the wait for this crossing began, and TurnUntil when the turn it
	// was given between departures is over (crossing_turn.go).
	RefusedAt time.Time `json:"refusedAt,omitzero"`
	TurnUntil time.Time `json:"turnUntil,omitzero"`
	// WayRefusedAt is when it began to be refused with the way beyond held for it, and
	// Way what has become of that way (way_beyond.go).
	WayRefusedAt time.Time  `json:"wayRefusedAt,omitzero"`
	Way          *WayBeyond `json:"way,omitempty"`
	// Started records that the aircraft has been seen on the pavement. Distance
	// alone cannot tell an aircraft holding short from one that has finished
	// crossing.
	Started bool `json:"started,omitempty"`
	// Rounding records that the aircraft has been seen close to the runway past
	// the end of it, where a taxi round the end goes.
	Rounding bool `json:"rounding,omitempty"`
	// Heard is the cockpit saying the crossing played.
	Heard bool `json:"heard,omitempty"`
	// ReadBack is the pilot having said the crossing back. Until then, what the
	// pilot says next is checked against it first.
	ReadBack bool `json:"readBack,omitempty"`
	// HoldUntil is when the hold on the runway for it runs out, and Renewed that
	// it was taken again once for an aircraft that had not started.
	HoldUntil time.Time `json:"holdUntil,omitzero"`
	Renewed   bool      `json:"renewed,omitempty"`
	// Stopped is the aircraft standing past where it was cleared (crossing_stopped.go).
	Stopped *CrossingStopped `json:"stopped,omitempty"`
	// Cancelled is the crossing taken back before the aircraft started, until it
	// is cleared again.
	Cancelled *CancelledCrossing `json:"cancelled,omitempty"`
}

// crossingExpected is Ground saying an aircraft is on its way here to cross.
type crossingExpected struct {
	Runway          string `json:"runway"`
	Destination     string `json:"destination,omitempty"`
	Intersection    string `json:"intersection,omitempty"`
	AnotherCrossing *bool  `json:"anotherCrossing,omitempty"`
	Passing         *place `json:"passing,omitempty"`
	Lender          string `json:"lender,omitempty"`
}

// crossingIssued is the clearance this position gave, in the words it used.
type crossingIssued struct {
	Runway string `json:"runway"`
	ID     string `json:"id"`
	contract.Phrase
	HoldShort string `json:"holdShort,omitempty"`
	// Meters is how far from the runway the aircraft was.
	Meters float64 `json:"meters,omitempty"`
	// Side is which side of it the aircraft was on (sideOf).
	Side int `json:"side,omitempty"`
	// PastEnd is the aircraft beyond an end of it (pastTheEnd).
	PastEnd bool `json:"pastEnd,omitempty"`
	// At is where the aircraft was.
	At *place `json:"at,omitempty"`
	// HoldUntil is when the hold on the runway for it runs out, and SaidAt when it
	// was given.
	HoldUntil time.Time `json:"holdUntil,omitzero"`
	SaidAt    time.Time `json:"saidAt,omitzero"`
}

// crossingRounding is the aircraft seen close to the runway past its end.
type crossingRounding struct {
	Runway string `json:"runway"`
}

// crossingStarted is the aircraft seen on the pavement.
type crossingStarted struct {
	Runway string `json:"runway"`
	// Side is which side of it the aircraft started from, for one never cleared.
	Side int `json:"side,omitempty"`
}

// crossingWithdrawn is a crossing this position cleared and the aircraft never
// heard. The aircraft is still at the hold line.
type crossingWithdrawn struct {
	Runway string `json:"runway"`
	Reason string `json:"reason,omitempty"`
}

// facilityWorked is the airport this record is about, recorded when it is
// first worked at that field and again when the aircraft reaches another.
type facilityWorked = contract.FacilityWorked
