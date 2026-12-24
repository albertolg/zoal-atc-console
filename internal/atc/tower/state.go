package tower

import (
	"encoding/json"
	"fmt"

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
	eventCrossingHeld          = "tower.crossing_held"
	eventCrossingWithdrawn     = "tower.crossing_withdrawn"
	eventGoAroundIssued        = "tower.go_around_issued"
	eventEmergencyDeclared     = "tower.emergency_declared"
	eventGaveWay               = "tower.gave_way"
	eventGaveWayReadBack       = "tower.gave_way_read_back"
	eventGoAroundAcknowledged  = "tower.go_around_acknowledged"
	eventGoAroundSeen          = "tower.go_around_seen"
	eventRolledOut             = "tower.arrival_on_the_runway"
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
	// ReadBack is the pilot having said the hold short back, so it is no
	// longer owed (#1123).
	ReadBack bool `json:"readBack,omitempty"`
}

// Continuing is an arrival this position told to continue because the runway
// was not available, and owes a landing clearance (T28).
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
// the aircraft actually received it.
//
// Heard and ReadBack are separate on purpose. Heard is the aircraft's own
// delivery report. ReadBack is the pilot repeating the clearance correctly. A
// console that conflates the two comes to believe it cleared aircraft that were
// never told anything, onto runways it then keeps holding for them.
type Clearance struct {
	ID   string        `json:"id"`
	Kind ClearanceKind `json:"kind"`
	// Runway is the end as it was spoken; Pavement is the whole runway, which
	// is what the authority is held on.
	Runway   string `json:"runway"`
	Pavement string `json:"pavement"`
	// Text is exactly what went out, so a correction or a repeat is the same
	// clearance rather than a second one built from state that has moved.
	contract.Phrase
	// Initial is the heading a takeoff clearance assigned, where it assigned
	// one, so the departure's course is a fact rather than words to re-read.
	Initial   initialHeading `json:"initial"`
	Heard     bool           `json:"heard,omitempty"`
	ReadBack  bool           `json:"readBack,omitempty"`
	Reminders uint8          `json:"reminders,omitempty"`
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
	// Unheard is the runway clearance this position took back because it
	// never played in the cockpit: it was withdrawn, and the runway given
	// back. The pilot's "say again" is a request for it, and it is decided
	// again rather than recited (T-2).
	Unheard *Unheard `json:"unheard,omitempty"`
	// Asking is the transmission this controller heard, could not place,
	// and stood the pilot by about. The words are kept because the
	// activation that answers them is not the one that heard them:
	// answering reasons, and that takes tens of seconds.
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

	// HoldsPavement is the runway this flight has been given, and Purpose is
	// what it was given for. It outlives a clearance: a crossing is authority
	// with no transmission of Tower's own, and a withdrawn clearance gives the
	// pavement back without either.
	HoldsPavement string `json:"holdsPavement,omitempty"`
	HoldPurpose   string `json:"holdPurpose,omitempty"`

	// Crossing is the runway this aircraft was lent to Tower to get across,
	// and it is the whole difference between an aeroplane this position keeps
	// and one it gives back.
	Crossing *Crossing `json:"crossing,omitempty"`

	// ExpectedRunway is where Ground said this aircraft was going when it
	// handed them over, so a pilot who checks in without naming a runway is not
	// asked about the one they are already holding short of.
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
	// aircraft in distress needed, kept so its readback is checked rather
	// than answered "say again" for want of a clearance (#1321).
	GaveWay *GaveWay `json:"gaveWay,omitempty"`
	// GoAroundAcknowledged is the pilot having said "going around" after this
	// position sent them around. Until then that is the call expected of
	// them, not another inbound report.
	GoAroundAcknowledged bool `json:"goAroundAcknowledged,omitempty"`
	// WentAroundFrom is the runway this position sent the aircraft around
	// from. A pilot who lands anyway is still on it, and still this
	// position's to send to Ground once clear (T37).
	WentAroundFrom string `json:"wentAroundFrom,omitempty"`
	// OnThePavement is an arrival seen on the ground on its runway. Until
	// it has been, being on the ground away from the runway is landing
	// short of it, not having turned off it.
	OnThePavement bool   `json:"onThePavement,omitempty"`
	HandedTo      string `json:"handedTo,omitempty"`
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
	// Traffic is what was on the pavement, when the picture named it. A
	// go-around an operator cannot explain afterwards is one nobody trusts.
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
	To          contract.Role        `json:"to"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
	// Words are the instruction as it was said, so it can be said again.
	Words string                       `json:"words,omitempty"`
	Said  map[contract.Language]string `json:"said,omitempty"`
}

// handoffTaken is this position taking back an aircraft it had handed on:
// Ground sending it here again after a crossing, or Approach after a landing
// it was given back for.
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

// flightSessionEnded carries nothing: which session ended is the input's own
// business, and everything about it is forgotten.
type flightSessionEnded struct{}

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	if handled, err := s.applyRelease(event); handled {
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
		// A new session in the same airframe is a different journey. All of
		// it goes rather than chosen fields, because the failures this fixes
		// were fields nobody thought to choose (Ground's G39 was the same
		// shape).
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
		s.HeldShort = &HeldShort{Runway: payload.Runway, Pavement: payload.Pavement}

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
		clearance := payload.Clearance
		s.Clearance = &clearance
		s.GoAroundIssued = false
		s.WentAroundFrom = ""
		s.GoAroundAcknowledged = false
		s.HandedTo, s.HandedToHz = "", 0
		// A clearance onto a runway is what the aircraft is doing now, and its
		// readback is checked against it, not against a crossing (T17).
		s.Crossing = nil

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.Clearance != nil && s.Clearance.ID == payload.ID {
			s.Clearance.Heard = true
			s.Clearance.Reminders = 0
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
			// The pilot never heard it, so nobody was cleared onto anything.
			if payload.Reason != "pilot_went_around" {
				s.Unheard = &Unheard{Kind: s.Clearance.Kind, Runway: s.Clearance.Runway}
			}
			s.Clearance = nil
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
			s.Clearance.Reminders++
		}

	case eventRunwayHeld:
		payload, err := contract.DecodeEvent[runwayHeld](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.HoldsPavement = payload.Pavement
		s.HoldPurpose = payload.Purpose
		s.OnThePavement = false

	case eventRunwayReleased:
		payload, err := contract.DecodeEvent[runwayReleased](contract.RoleTower, event)
		if err != nil {
			return err
		}
		if s.HoldsPavement == payload.Pavement {
			s.HoldsPavement = ""
			s.HoldPurpose = ""
		}
		if payload.Reason == reasonCrossingComplete {
			// Across and off the pavement: the crossing is over. Kept, it
			// answered the aircraft's next request — for the runway it was
			// taxiing to — with the crossing it had already finished (T6).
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
		s.Crossing = &Crossing{
			Runway: payload.Runway, Destination: payload.Destination,
			Intersection: payload.Intersection, Lender: payload.Lender,
		}

	case eventCrossingIssued:
		payload, err := contract.DecodeEvent[crossingIssued](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.Unheard = nil
		if s.Crossing != nil {
			s.Crossing.Issued = payload.ID
			s.Crossing.IssuedMeters = payload.Meters
			s.Crossing.IssuedSide = payload.Side
			s.Crossing.Phrase = payload.Phrase
			s.Crossing.HoldShort = payload.HoldShort
		}
		// Clearing an aircraft across a runway is working it. A hand-back
		// still recorded from before — Ground's aircraft sent here once
		// already, or the last flight's arrival — would otherwise make the
		// crossing's end give the runway back and say nothing: out of
		// Ottawa, "cross runway three two" was never followed by "contact
		// Ground".
		s.HandedTo, s.HandedToHz = "", 0

	case eventCrossingHeld:
		if _, err := contract.DecodeEvent[crossingHeld](contract.RoleTower, event); err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.Held = true
		}

	case eventCrossingStarted:
		if _, err := contract.DecodeEvent[crossingStarted](contract.RoleTower, event); err != nil {
			return err
		}
		if s.Crossing != nil {
			s.Crossing.Started = true
		}

	case eventCrossingWithdrawn:
		if _, err := contract.DecodeEvent[crossingWithdrawn](contract.RoleTower, event); err != nil {
			return err
		}
		// The clearance is gone and the expectation is not: the aircraft is
		// still here to cross, and asking again is what a pilot at a hold line
		// does. What must not survive is the issued transmission, or this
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
		s.Continuing = nil
		s.Clearance = nil
		s.GoAroundAcknowledged = false

	case eventGoAroundSeen:
		payload, err := contract.DecodeEvent[goAroundSeen](contract.RoleTower, event)
		if err != nil {
			return err
		}
		// As if this position had sent it around and been told "going
		// around": the approach is over, nothing is owed, and a pilot who
		// lands after all is still on this position's runway (T37).
		s.WentAroundFrom = payload.Runway
		s.GoAroundIssued, s.GoAroundAcknowledged = true, true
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

	case eventRolledOut:
		s.OnThePavement = true

	case eventGoAroundAcknowledged:
		// The pilot has said they are going around: the call Tower's
		// go-around asked for has been made.
		s.GoAroundAcknowledged = true

	case eventHandoffTaken:
		if _, err := contract.DecodeEvent[handoffTaken](contract.RoleTower, event); err != nil {
			return err
		}
		// The aircraft is this position's again, so the hand-off it made
		// earlier is history rather than where the pilot is.
		s.HandedTo, s.HandedToHz = "", 0

	case eventHandedOff:
		payload, err := contract.DecodeEvent[handedOff](contract.RoleTower, event)
		if err != nil {
			return err
		}
		s.HeldShort = nil
		s.Continuing = nil
		s.Unheard = nil
		s.HandedTo = string(payload.To)
		s.Handoff, s.HandoffSaid = payload.Words, payload.Said
		s.HandedToHz = payload.FrequencyHz
		s.Clearance = nil
		// Handed on, the aircraft is not being crossed any more. At CYYZ the
		// pilot reported across 33R and was sent back to Ground, and the
		// crossing stayed on record unread back: the takeoff clearance off 33L
		// afterwards was read back and answered "negative, cross runway three
		// three right" (T17).
		s.Crossing = nil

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
	return nil
}

// Crossing is an aircraft Ground lent this position to put over a runway.
//
// It is not a clearance and it is not authority: the pavement is taken from
// contract.Runways like any other, and the clearance is a transmission of this
// position's own. What this records is that the aeroplane is here to cross
// rather than to depart, and therefore that somebody is expecting it back.
type Crossing struct {
	// Intersection is the intersection departure the pilot asked Ground for
	// at Destination, carried so a crossing that ends at the departure runway
	// clears the takeoff from it.
	Intersection string `json:"intersection,omitempty"`
	Runway       string `json:"runway"`
	// Destination is where Ground's taxi was going, carried so the hand-back
	// names the runway the aircraft is still heading for.
	Destination string `json:"destination,omitempty"`
	// Lender is the Ground position that handed the aircraft over to be
	// crossed, and the one it goes back to. Ground's sectors are drawn over
	// the aerodrome, so the far side of a runway can be another sector's:
	// at Toronto WJA647 crossed 23 from Ground South, was sent to Ground
	// North, which had no taxi for it, and sat at the 15L hold line with
	// nobody to hand it to Tower while every departure queued behind it.
	Lender string `json:"lender,omitempty"`
	// HoldShort is the runway the clearance said to hold short of beyond this
	// one: the departure runway, close enough on the other side that the
	// aircraft stays here to depart rather than going back to Ground.
	HoldShort string `json:"holdShort,omitempty"`
	// Issued is the transmission that put them across, empty until the words
	// have actually gone out.
	Issued string `json:"issued,omitempty"`
	// IssuedMeters is how far from the runway the aircraft was when it was
	// cleared across. Zero on a crossing from before it was kept.
	IssuedMeters float64 `json:"issuedMeters,omitempty"`
	// IssuedSide is the side of the runway it was cleared from, so that being
	// across is being on the other one. Zero on a crossing from before it was
	// kept.
	IssuedSide int `json:"issuedSide,omitempty"`
	contract.Phrase
	// Held records that the crossing was asked for and refused for traffic.
	// The aircraft is holding short on this frequency and is owed the
	// crossing: Tower gives it when the runway is free, without being asked
	// again (FAA JO 7110.65 3-7-2).
	Held bool `json:"held,omitempty"`
	// Started records that the aircraft has been seen on the pavement.
	//
	// It exists because "is it clear of the runway" cannot be answered by
	// distance alone. An aircraft correctly holding short of CYYZ 15L is 132
	// metres from the centreline — inside the margin that means "on it" — so a
	// crossing that has not begun looks exactly like one in progress, and the
	// release that ends it can never fire. The aeroplane has to be seen to get
	// on before getting off means anything.
	Started bool `json:"started,omitempty"`
	// Heard is the cockpit saying the crossing played.
	Heard bool `json:"heard,omitempty"`
	// ReadBack is the pilot having said the crossing back. A crossing is a
	// clearance onto a runway and is read back like one; until it has been,
	// what the pilot says next is checked against it first.
	ReadBack bool `json:"readBack,omitempty"`
}

// crossingExpected is Ground saying an aircraft is on its way here to cross.
type crossingExpected struct {
	Runway       string `json:"runway"`
	Destination  string `json:"destination,omitempty"`
	Intersection string `json:"intersection,omitempty"`
	Lender       string `json:"lender,omitempty"`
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
}

// crossingStarted is the aircraft seen on the pavement.
type crossingStarted struct {
	Runway string `json:"runway"`
}

// crossingWithdrawn is a crossing this position cleared and the aircraft never
// heard. The pavement goes back and the aeroplane is still at the line.
type crossingWithdrawn struct {
	Runway string `json:"runway"`
	Reason string `json:"reason,omitempty"`
}

// facilityWorked is the airport this record is about, recorded when it is
// first worked at that field and again when the aircraft reaches another.
type facilityWorked = contract.FacilityWorked
