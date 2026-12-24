package oceanic

import (
	"encoding/json"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	eventPilotTurnObserved     = "oceanic.pilot_turn_observed"
	eventFlightSessionEnded    = "oceanic.flight_session_ended"
	eventClearanceWorked       = "oceanic.clearance_worked"
	eventTurnUnplaced          = "oceanic.turn_unplaced"
	eventQuestionAnswered      = "oceanic.question_answered"
	eventQuestionElsewhere     = "oceanic.question_elsewhere"
	eventQuestionUnanswered    = "oceanic.question_unanswered"
	eventQuestionRetired       = "oceanic.question_retired"
	eventQuestionDeferred      = "oceanic.question_deferred"
	eventQuestionPrepared      = "oceanic.question_prepared"
	eventPositionReported      = "oceanic.position_reported"
	eventAltitudeQueried       = "oceanic.altitude_queried"
	eventLevelIssued           = "oceanic.level_issued"
	eventLevelRefused          = "oceanic.level_refused"
	eventTransmissionConfirmed = "oceanic.transmission_confirmed"
	eventLevelWithdrawn        = "oceanic.level_withdrawn"
	eventReadbackRejected      = "oceanic.readback_rejected"
	eventReadbackOverdue       = "oceanic.readback_overdue"
	eventHandedOff             = "oceanic.handed_off"
	eventEmergencyDeclared     = "oceanic.emergency_declared"
	eventCoordinationSeen      = "oceanic.coordination_received"
	eventDeliveryRecorded      = "oceanic.delivery_recorded"
)

// Level is a flight level this controller assigned.
type Level struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt"`
	Text       string `json:"text"`
	// Said is the same instruction in every other language Oceanic speaks.
	Said      map[contract.Language]string `json:"said,omitempty"`
	Heard     bool                         `json:"heard,omitempty"`
	ReadBack  bool                         `json:"readBack,omitempty"`
	Reminders uint8                        `json:"reminders,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (l *Level) awaited() string {
	if l == nil || l.ReadBack {
		return ""
	}
	return l.ID
}

// State is private to Oceanic. No other controller may import or decode it.
type State struct {
	// Emergency is the emergency this aircraft is in, once declared.
	Emergency *Emergency `json:"emergency,omitempty"`
	// Clearance is the clearance this record is about, from the strip Delivery
	// posted. A flight keeps one ID for every journey it flies, and an en-route
	// position's record carries on across centres within one, so neither the
	// flight nor the airspace says when a journey ended. A new clearance does.
	Clearance     string `json:"clearance,omitempty"`
	SchemaVersion uint16 `json:"schemaVersion"`
	// Asking is the transmission this controller heard, could not place,
	// and stood the pilot by about. The words are kept because the
	// activation that answers them is not the one that heard them:
	// answering reasons, and that takes tens of seconds.
	Asking     *answer.Question `json:"asking,omitempty"`
	PilotTurns uint64           `json:"pilotTurns"`
	LastIntent string           `json:"lastIntent,omitempty"`
	// AlsoHeard is what the last transmission said besides the act that was
	// answered.
	AlsoHeard []string `json:"alsoHeard,omitempty"`

	// Reports counts the position reports this aircraft has made, because on a
	// procedural position that is the whole of what the controller knows about
	// an aircraft between one report and the next.
	Reports uint64 `json:"reports,omitempty"`
	// ReportedAltitudeFt is the level the pilot last said they were at, and
	// NextFix is where they said they were going. Both are the pilot's words:
	// nothing here confirms a fix, because no fix data reaches a controller.
	ReportedAltitudeFt int    `json:"reportedAltitudeFt,omitempty"`
	NextFix            string `json:"nextFix,omitempty"`
	// AltitudeQueried is set when the level the pilot reported did not match
	// the one the simulator says they are at, and this controller has asked
	// about it once.
	AltitudeQueried bool `json:"altitudeQueried,omitempty"`

	Assigned *Level `json:"assigned,omitempty"`

	HandedTo string `json:"handedTo,omitempty"`
	// HandedFrequencyHz is the channel the handoff named, which the cockpit
	// offers as one press to tune.
	HandedFrequencyHz contract.FrequencyHz `json:"handedFrequencyHz,omitempty"`
	// Offers is this position's side of the handoff protocol.
	Offers contract.HandoffOffers `json:"offers"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
}

func initialState() State { return State{SchemaVersion: stateSchema} }

func encodeState(state State) json.RawMessage {
	return contract.EncodeState(contract.RoleOceanic, state)
}

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleOceanic, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

type pilotTurnObserved = contract.TurnObserved
type positionReported struct {
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	NextFix    string `json:"nextFix,omitempty"`
}
type altitudeQueried struct {
	ReportedFt int `json:"reportedFt"`
	ObservedFt int `json:"observedFt"`
}
type levelIssued struct {
	Level Level `json:"level"`
}
type levelRefused struct {
	AltitudeFt int    `json:"altitudeFt"`
	Reason     string `json:"reason"`
}
type transmissionConfirmed struct {
	ID       string `json:"id"`
	ReadBack bool   `json:"readBack,omitempty"`
}
type levelWithdrawn struct {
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
type handedOff struct {
	To          contract.Role        `json:"to"`
	Station     string               `json:"station,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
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
	switch event.Kind {
	case eventClearanceWorked:
		payload, err := contract.DecodeEvent[clearanceWorked](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		if payload.Reset || (s.Clearance != "" && s.Clearance != payload.Clearance) {
			// A different clearance is a different journey, and everything
			// remembered was about the last one.
			*s = State{SchemaVersion: s.SchemaVersion}
		}
		s.Clearance = payload.Clearance

	case eventFlightSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleOceanic, event); err != nil {
			return err
		}
		// A new session in the same airframe is a different journey. All of
		// it goes rather than chosen fields, because the failures this fixes
		// were fields nobody thought to choose (Ground's G39 was the same
		// shape).
		*s = State{SchemaVersion: s.SchemaVersion}

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		s.AlsoHeard = payload.Also

	case eventPositionReported:
		payload, err := contract.DecodeEvent[positionReported](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		s.Reports++
		if payload.AltitudeFt > 0 {
			s.ReportedAltitudeFt = payload.AltitudeFt
		}
		if payload.NextFix != "" {
			s.NextFix = payload.NextFix
		}
		s.AltitudeQueried = false

	case eventAltitudeQueried:
		if _, err := contract.DecodeEvent[altitudeQueried](contract.RoleOceanic, event); err != nil {
			return err
		}
		s.AltitudeQueried = true

	case eventLevelIssued:
		payload, err := contract.DecodeEvent[levelIssued](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		level := payload.Level
		s.Assigned = &level

	case eventLevelRefused:
		if _, err := contract.DecodeEvent[levelRefused](contract.RoleOceanic, event); err != nil {
			return err
		}

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		if s.Assigned != nil && s.Assigned.ID == payload.ID {
			s.Assigned.Heard = true
			s.Assigned.Reminders = 0
			if payload.ReadBack {
				s.Assigned.ReadBack = true
			}
		}

	case eventLevelWithdrawn:
		payload, err := contract.DecodeEvent[levelWithdrawn](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		if s.Assigned != nil && s.Assigned.ID == payload.ID {
			s.Assigned = nil
		}

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleOceanic, event); err != nil {
			return err
		}

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		if s.Assigned != nil && s.Assigned.ID == payload.ID {
			s.Assigned.Reminders++
		}

	case eventHandedOff:
		payload, err := contract.DecodeEvent[handedOff](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		s.HandedTo = string(payload.To)
		s.HandedFrequencyHz = payload.FrequencyHz
		s.Offers.Transferred()

	case eventHandoffOffered:
		payload, err := contract.DecodeEvent[contract.PendingOffer](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		s.Offers.Offered(payload)

	case eventHandoffAnswered:
		payload, err := contract.DecodeEvent[contract.HandoffAnswered](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		s.Offers.Answered(payload)

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure = ""
		} else {
			s.LastDeliveryFailure = payload.Reason
		}

	case eventEmergencyDeclared:
		payload, err := contract.DecodeEvent[emergencyDeclared](contract.RoleOceanic, event)
		if err != nil {
			return err
		}
		emergency := payload.Emergency
		s.Emergency = &emergency

	default:
		return fmt.Errorf("oceanic: cannot reduce foreign or unknown event %q", event.Kind)
	}
	return nil
}

// clearanceWorked is the clearance this record is about.
type clearanceWorked = contract.ClearanceWorked

// words is this level's instruction as it went out, in whichever language it
// is asked for.
func (l *Level) words() contract.Words { return kept(l.Text, l.Said) }
