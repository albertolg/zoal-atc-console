package departure

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Departure's private vocabulary, namespaced to this role because no other
// controller may decode this state. Recorded flights carry these names.
const (
	eventSafetyAlert = "departure.safety_alert"
	eventLevelOwed   = "departure.level_owed"
	eventAlertEnded  = "departure.alert_ended"
)

const (
	eventPilotTurnObserved     = "departure.pilot_turn_observed"
	eventFlightSessionEnded    = "departure.flight_session_ended"
	eventFacilityWorked        = "departure.facility_worked"
	eventTurnUnplaced          = "departure.turn_unplaced"
	eventQuestionAnswered      = "departure.question_answered"
	eventQuestionElsewhere     = "departure.question_elsewhere"
	eventQuestionUnanswered    = "departure.question_unanswered"
	eventQuestionRetired       = "departure.question_retired"
	eventQuestionDeferred      = "departure.question_deferred"
	eventQuestionPrepared      = "departure.question_prepared"
	eventRadarContact          = "departure.radar_contact"
	eventClimbIssued           = "departure.climb_issued"
	eventVectorIssued          = "departure.vector_issued"
	eventVectorEnded           = "departure.vector_ended"
	eventVectorHeld            = "departure.vector_held"
	eventClimbRefused          = "departure.climb_refused"
	eventAltitudeRequested     = "departure.altitude_requested"
	eventTransmissionConfirmed = "departure.transmission_confirmed"
	eventClimbWithdrawn        = "departure.climb_withdrawn"
	eventReadbackRejected      = "departure.readback_rejected"
	eventReadbackOverdue       = "departure.readback_overdue"
	eventTrafficCalled         = "departure.traffic_called"
	eventAltitudeQueried       = "departure.altitude_queried"
	eventHandedOff             = "departure.handed_off"
	eventEmergencyDeclared     = "departure.emergency_declared"
	eventExpectedFrom          = "departure.expected_from_tower"
	eventNewDeparture          = "departure.new_departure"
	eventSeenDeparting         = "departure.seen_departing"
	eventHandoffWithdrawn      = "departure.handoff_withdrawn"
	eventFieldUnavailable      = "departure.field_unavailable"
	eventCoordinationSeen      = "departure.coordination_received"
	eventDeliveryRecorded      = "departure.delivery_recorded"
	eventSpeedIssued           = "departure.speed_issued"
	eventSpeedWithdrawn        = "departure.speed_withdrawn"
	eventSpacingWorked         = "departure.spacing_worked"
	eventTerrainAlert          = "departure.terrain_alert"
	eventTerrainUnheard        = "departure.terrain_alert_unheard"
	eventTerrainAnswered       = "departure.terrain_alert_answered"
	eventTerrainCleared        = "departure.terrain_cleared"
	eventLeftFrequency         = "departure.left_frequency"
)

// Climb is an altitude Departure assigned, and how sure it is that the aircraft
// received it.
type Climb struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt"`
	contract.Phrase
	// Own is the climb's words alone, where Text also carries the vector it
	// went out with. When that vector ends or is replaced before the pilot has
	// read the climb back, Text becomes this, so a reminder does not repeat the
	// old heading.
	Own string `json:"own,omitempty"`
	// OwnSaid is Own in every other language.
	OwnSaid map[contract.Language]string `json:"ownSaid,omitempty"`
	// Issued is when it went out. The most recently issued instruction is the
	// one a readback is checked against.
	Issued    time.Time `json:"issued"`
	Heard     bool      `json:"heard,omitempty"`
	ReadBack  bool      `json:"readBack,omitempty"`
	Reminders uint8     `json:"reminders,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (c *Climb) awaited() string {
	if c == nil || c.ReadBack {
		return ""
	}
	return c.ID
}

// sharesVector reports whether the climb still waiting for its readback went
// out in the same transmission as the vector this position is flying.
func (s *State) sharesVector() bool {
	return s.Climb != nil && !s.Climb.ReadBack && s.Vector != nil && s.Climb.ID == s.Vector.ID
}

// vectorGone leaves a climb that shared the ending vector's transmission
// with its own words.
func (s *State) vectorGone() {
	if s.sharesVector() && s.Climb.Own != "" {
		s.Climb.Phrase = contract.Phrase{Text: s.Climb.Own, Said: s.Climb.OwnSaid}
		s.Climb.Own, s.Climb.OwnSaid = "", nil
	}
}

// State is private to Departure. No other controller may import or decode it.
type State struct {
	// Emergency is the emergency this aircraft is in, once declared.
	Emergency *Emergency `json:"emergency,omitempty"`
	// Facility is the airport this record is about. A flight keeps one ID for
	// the whole journey, so the same record is met again at the next field.
	Facility string `json:"facility,omitempty"`
	// WantedFt is a level traffic kept the aircraft from. It is owed, and given
	// without the pilot asking once the traffic is clear.
	WantedFt int `json:"wantedFt,omitempty"`
	// AlertedTracks are the aircraft this one has had a safety alert about, so
	// one encounter is one alert.
	AlertedTracks []string `json:"alertedTracks,omitempty"`
	// UrgentTracks are those of them alerted about for unsafe proximity
	// (2-1-6). One kept apart with an ordinary instruction first may still be
	// alerted about, once, if that did not do it.
	UrgentTracks []string `json:"urgentTracks,omitempty"`
	// Separations are the turns and levels given for traffic that no word has
	// come of, and SeparationOwed when the first of a run dropped unsaid was
	// decided (separation_unheard.go).
	Separations    []separationDecision `json:"separations,omitempty"`
	SeparationOwed time.Time            `json:"separationOwed,omitzero"`
	// Headings are what each heading with no word of it yet replaced
	// (heading_unheard.go).
	Headings      []headingBefore `json:"headings,omitempty"`
	SchemaVersion uint16          `json:"schemaVersion"`
	// Asking is the transmission this controller heard, could not place, and
	// told the pilot to stand by about. It is kept because a later activation
	// answers it.
	Asking     *answer.Question `json:"asking,omitempty"`
	PilotTurns uint64           `json:"pilotTurns"`
	LastIntent string           `json:"lastIntent,omitempty"`
	// AlsoHeard is what the last transmission said besides the act that was
	// answered.
	AlsoHeard []string `json:"alsoHeard,omitempty"`

	// Identified is radar contact, said by this controller. Until then nothing
	// it does is radar control.
	Identified bool `json:"identified,omitempty"`
	// ReportedAltitudeFt is the altitude the pilot said they were climbing to
	// when they checked in. It is hearsay about another position's clearance,
	// so it is kept apart from Climb.
	ReportedAltitudeFt int `json:"reportedAltitudeFt,omitempty"`
	// RequestedAltitudeFt is the last level the pilot asked this position for.
	// A request is not a clearance, but it says how high the flight is going
	// when no strip does (goingTo).
	RequestedAltitudeFt int `json:"requestedAltitudeFt,omitempty"`
	// ClearedAltitudeFt is the cleared level as the strip carries it. It is
	// kept apart from Climb and ReportedAltitudeFt because the three can
	// disagree.
	ClearedAltitudeFt int `json:"clearedAltitudeFt,omitempty"`
	// QueriedAboveFt is the assigned level this position has already asked
	// about once, because the aircraft was above it. It is the level and not a
	// flag, so a new assignment can be asked about again.
	QueriedAboveFt int `json:"queriedAboveFt,omitempty"`
	// IdentifiedByCode records that identification came from the target
	// displaying the discrete code the clearance assigned (7110.65 5-3-1 b)
	// rather than from having watched it leave this field.
	IdentifiedByCode bool `json:"identifiedByCode,omitempty"`

	Climb *Climb `json:"climb,omitempty"`
	// Vector is the heading or direct this position last gave. Nil means the
	// aircraft is on its own navigation.
	Vector *Vector `json:"vector,omitempty"`
	// VectorHeld is a turn the aircraft is owed that the ground ahead kept
	// back. It is given once the aircraft is high enough for it (terrain.go).
	VectorHeld bool `json:"vectorHeld,omitempty"`
	// TerrainAlert is the alert this aircraft was given for the ground, until
	// it has flown clear of it.
	TerrainAlert *TerrainAlert `json:"terrainAlert,omitempty"`
	// Speed is the speed this position last assigned or took off, while it is
	// being read back or is in force.
	Speed *Speed `json:"speed,omitempty"`
	// SpacedTracks are the leaders this aircraft was overtaking that this
	// position has already acted on, so one encounter is one remedy.
	SpacedTracks []string `json:"spacedTracks,omitempty"`

	// Reminding is the last reminder about each instruction still to be read back,
	// while it has one (reminder.go).
	Reminding []Reminder `json:"reminding,omitempty"`

	// CallTookSeconds is how long this position's last instruction took to reach
	// the pilot: its wait for the channel and the saying of it (handoff_lead.go).
	CallTookSeconds int `json:"callTookSeconds,omitempty"`

	DepartureRunway string `json:"departureRunway,omitempty"`
	// DepartureField is the airport Tower handed the aircraft up from.
	DepartureField string `json:"departureField,omitempty"`
	// SeenDeparting is this departure's target seen within a mile of the end of
	// its runway, which identifies it before it calls (seen_departing.go).
	SeenDeparting bool   `json:"seenDeparting,omitempty"`
	HandedTo      string `json:"handedTo,omitempty"`
	// LeftFrequency is an aircraft handed on and seen off this frequency. If it
	// is heard here again it is arriving: where Departure and Approach share a
	// channel, only Approach watches it against the ground.
	LeftFrequency bool `json:"leftFrequency,omitempty"`
	// HandedFrequencyHz is the channel the handoff named, which the cockpit
	// offers as one press to tune.
	HandedFrequencyHz contract.FrequencyHz `json:"handedFrequencyHz,omitempty"`
	// Handoff is the contact instruction that handed the aircraft on.
	Handoff string `json:"handoff,omitempty"`
	// HandoffHz is the channel Handoff named.
	HandoffHz contract.FrequencyHz `json:"handoffHz,omitempty"`
	// HandoffSaid is Handoff in every other language.
	HandoffSaid map[contract.Language]string `json:"handoffSaid,omitempty"`
	// Offers is this position's side of the handoff protocol.
	Offers contract.HandoffOffers `json:"offers"`
	// TrafficCalled counts the advisories given, and CalledTracks remembers
	// which targets, so one aircraft is not told about the same traffic on
	// every position report.
	TrafficCalled uint8    `json:"trafficCalled,omitempty"`
	CalledTracks  []string `json:"calledTracks,omitempty"`
	// TrafficCalledAt is when the last advisory went out, so the next one
	// waits its turn on the frequency.
	TrafficCalledAt time.Time `json:"trafficCalledAt"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
	LastFieldIssue      string `json:"lastFieldIssue,omitempty"`
}

// Called reports whether this target has already been pointed out.
func (s *State) Called(trackID string) bool {
	return slices.Contains(s.CalledTracks, trackID)
}

func initialState() State { return State{SchemaVersion: stateSchema} }

func encodeState(state State) json.RawMessage {
	return contract.EncodeState(contract.RoleDeparture, state)
}

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleDeparture, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

type pilotTurnObserved = contract.TurnObserved
type radarContact struct {
	// ClearedAltitudeFt is the level on the public strip and ByCode that the
	// target was identified by the code it is squawking. Both travel on the
	// event, so the journal says what this controller knew when it said "radar
	// contact".
	ClearedAltitudeFt int     `json:"clearedAltitudeFt,omitempty"`
	ByCode            bool    `json:"byCode,omitempty"`
	DistanceNM        float64 `json:"distanceNm"`
	Bearing           string  `json:"bearing,omitempty"`
	AltitudeFt        int     `json:"altitudeFt,omitempty"`
}
type vectorIssued struct {
	Vector Vector `json:"vector"`
}

type vectorEnded struct {
	ID string `json:"id"`
	// SaidIn is the call that told the pilot so, where one did.
	SaidIn string `json:"saidIn,omitempty"`
}

type climbIssued struct {
	Climb Climb `json:"climb"`
}
type altitudeRequested struct {
	AltitudeFt int `json:"altitudeFt"`
}
type climbRefused struct {
	AltitudeFt int    `json:"altitudeFt"`
	Reason     string `json:"reason"`
}
type transmissionConfirmed struct {
	ID       string `json:"id"`
	ReadBack bool   `json:"readBack,omitempty"`
	// TookSeconds is how long one that has just played took since it was decided.
	TookSeconds int `json:"tookSeconds,omitempty"`
}
type climbWithdrawn struct {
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

// altitudeQueried is an aircraft found above the level this position assigned,
// with both numbers as they stood when the question was asked.
type altitudeQueried struct {
	AssignedFt int `json:"assignedFt"`
	ObservedFt int `json:"observedFt"`
}

type trafficCalled struct {
	TrackID    string    `json:"trackId"`
	Clock      int       `json:"clock"`
	DistanceNM float64   `json:"distanceNm"`
	At         time.Time `json:"at"`
}
type handedOff struct {
	To          contract.Role        `json:"to"`
	Station     string               `json:"station,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
	// Words are the instruction as it was said, so it can be repeated to a
	// pilot who still calls this position.
	Words string                       `json:"words,omitempty"`
	Said  map[contract.Language]string `json:"said,omitempty"`
}

// newDeparture is Tower handing up an aircraft whose last departure this
// position had already handed on. Everything remembered was about that one.
type newDeparture struct{}

type expectedFrom struct {
	Runway string `json:"runway,omitempty"`
	Field  string `json:"field,omitempty"`
}

type fieldUnavailable struct {
	Airport string `json:"airport,omitempty"`
	Reason  string `json:"reason"`
}
type coordinationSeen struct {
	Kind string `json:"kind"`
}
type deliveryRecorded = contract.DeliveryRecorded

// flightSessionEnded carries nothing: all state is forgotten with the session.
type flightSessionEnded struct{}

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	switch event.Kind {
	case eventFacilityWorked:
		payload, err := contract.DecodeEvent[facilityWorked](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		if s.Facility != "" && s.Facility != payload.Facility {
			// Another airport's position. Everything remembered was about the
			// field the aircraft left, but for what this field's Tower has said.
			next := State{SchemaVersion: s.SchemaVersion}
			if s.leftFrom(payload.Facility) {
				next.DepartureRunway, next.DepartureField = s.DepartureRunway, s.DepartureField
				next.SeenDeparting = s.SeenDeparting
			}
			*s = next
		}
		s.Facility = payload.Facility

	case eventFlightSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleDeparture, event); err != nil {
			return err
		}
		// A new session is a different journey, so the whole state goes and no
		// field can be left behind.
		*s = State{SchemaVersion: s.SchemaVersion}

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		s.AlsoHeard = payload.Also

	case eventRadarContact:
		payload, err := contract.DecodeEvent[radarContact](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.Identified = true
		s.IdentifiedByCode = payload.ByCode
		if payload.ClearedAltitudeFt > 0 {
			s.ClearedAltitudeFt = payload.ClearedAltitudeFt
		}
		if payload.AltitudeFt > 0 {
			s.ReportedAltitudeFt = payload.AltitudeFt
		}

	case eventVectorIssued:
		payload, err := contract.DecodeEvent[vectorIssued](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		assigned := payload.Vector
		if s.Vector != nil && s.Vector.ID != assigned.ID {
			s.vectorGone()
		}
		if (s.Vector == nil || s.Vector.ID != assigned.ID) && !assigned.Alert {
			s.keepHeading(assigned.ID, assigned.Spacing, false)
		}
		s.Vector = &assigned
		s.VectorHeld = false

	case eventTerrainAlert:
		payload, err := contract.DecodeEvent[terrainAlerted](contract.RoleDeparture, event)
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

	case eventLeftFrequency:
		s.LeftFrequency = true

	case eventSpeedIssued:
		payload, err := contract.DecodeEvent[speedIssued](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		speed := payload.Speed
		s.Speed = &speed

	case eventSpeedWithdrawn:
		payload, err := contract.DecodeEvent[vectorEnded](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		if s.Speed != nil && s.Speed.ID == payload.ID {
			s.Speed = nil
		}

	case eventSpacingWorked:
		payload, err := contract.DecodeEvent[spacingWorked](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.SpacedTracks = append(s.SpacedTracks, payload.TrackID)

	case eventVectorEnded:
		payload, err := contract.DecodeEvent[vectorEnded](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.keepHeading(payload.SaidIn, "", true)
		s.vectorGone()
		s.Vector = nil
		s.VectorHeld = false

	case eventHeadingUnheard:
		payload, err := contract.DecodeEvent[vectorEnded](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.headingUnsaid(payload.ID)

	case eventVectorHeld:
		if _, err := contract.DecodeEvent[vectorHeld](contract.RoleDeparture, event); err != nil {
			return err
		}
		s.VectorHeld = true

	case eventSafetyAlert:
		payload, err := contract.DecodeEvent[safetyAlert](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		if !slices.Contains(s.AlertedTracks, payload.TrackID) {
			s.AlertedTracks = append(s.AlertedTracks, payload.TrackID)
		}
		if !payload.Planned {
			s.UrgentTracks = append(s.UrgentTracks, payload.TrackID)
		}

	case eventAlertEnded:
		payload, err := contract.DecodeEvent[alertEnded](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		over := func(trackID string) bool { return trackID == payload.TrackID }
		s.AlertedTracks = slices.DeleteFunc(s.AlertedTracks, over)
		s.UrgentTracks = slices.DeleteFunc(s.UrgentTracks, over)

	case eventLevelOwed:
		payload, err := contract.DecodeEvent[levelOwed](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.WantedFt = payload.AltitudeFt

	case eventClimbIssued:
		payload, err := contract.DecodeEvent[climbIssued](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		climb := payload.Climb
		s.Climb = &climb
		if s.WantedFt != 0 && climb.AltitudeFt == s.WantedFt {
			s.WantedFt = 0
		}

	case eventAltitudeRequested:
		payload, err := contract.DecodeEvent[altitudeRequested](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.RequestedAltitudeFt = payload.AltitudeFt

	case eventClimbRefused:
		if _, err := contract.DecodeEvent[climbRefused](contract.RoleDeparture, event); err != nil {
			return err
		}

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.reminderDone(payload.ID, payload.ReadBack)
		if payload.TookSeconds > 0 {
			s.CallTookSeconds = payload.TookSeconds
		}
		// By ID, so the right one of two outstanding instructions is marked.
		if s.Climb != nil && s.Climb.ID == payload.ID {
			s.Climb.Heard = true
			s.Climb.Reminders = 0
			if payload.ReadBack {
				s.Climb.ReadBack = true
			}
		}
		if s.Vector != nil && s.Vector.ID == payload.ID {
			s.Vector.Heard = true
			s.Vector.Reminders = 0
			if payload.ReadBack {
				s.Vector.ReadBack = true
			}
		}
		if s.Speed != nil && s.Speed.ID == payload.ID {
			s.Speed.Heard = true
			s.Speed.Reminders = 0
			if payload.ReadBack {
				s.Speed.ReadBack = true
				if !s.Speed.restricted() {
					// "Resume normal speed", read back: nothing is in force.
					s.Speed = nil
				}
			}
		}

	case eventClimbWithdrawn:
		payload, err := contract.DecodeEvent[climbWithdrawn](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		if s.Climb != nil && s.Climb.ID == payload.ID {
			// The pilot never heard it, so they are still at the altitude they
			// had.
			s.Climb = nil
		}

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleDeparture, event); err != nil {
			return err
		}

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		if s.Climb != nil && s.Climb.ID == payload.ID {
			s.Climb.Reminders++
		}
		if s.Vector != nil && s.Vector.ID == payload.ID {
			s.Vector.Reminders++
		}
		if s.Speed != nil && s.Speed.ID == payload.ID {
			s.Speed.Reminders++
		}

	case eventReminderDecided:
		payload, err := contract.DecodeEvent[Reminder](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.reminding(payload)

	case eventReminderSettled:
		payload, err := contract.DecodeEvent[reminderSettled](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.reminderSettled(payload)

	case eventAltitudeQueried:
		payload, err := contract.DecodeEvent[altitudeQueried](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.QueriedAboveFt = payload.AssignedFt

	case eventTrafficCalled:
		payload, err := contract.DecodeEvent[trafficCalled](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.TrafficCalled++
		s.TrafficCalledAt = payload.At
		if !s.Called(payload.TrackID) {
			s.CalledTracks = append(s.CalledTracks, payload.TrackID)
		}

	case eventHandedOff:
		payload, err := contract.DecodeEvent[handedOff](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.HandedTo = string(payload.To)
		s.LeftFrequency = false
		s.HandedFrequencyHz = payload.FrequencyHz
		s.Handoff, s.HandoffSaid, s.HandoffHz = payload.Words, payload.Said, payload.FrequencyHz
		s.Offers.Transferred()

	case eventHandoffOffered:
		payload, err := contract.DecodeEvent[contract.PendingOffer](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.Offers.Offered(payload)

	case eventHandoffAnswered:
		payload, err := contract.DecodeEvent[contract.HandoffAnswered](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.Offers.Answered(payload)

	case eventHandoffWithdrawn:
		if _, err := contract.DecodeEvent[handoffWithdrawn](contract.RoleDeparture, event); err != nil {
			return err
		}
		s.withdrawHandoff()

	case eventNewDeparture:
		if _, err := contract.DecodeEvent[newDeparture](contract.RoleDeparture, event); err != nil {
			return err
		}
		*s = State{SchemaVersion: s.SchemaVersion, Facility: s.Facility}

	case eventExpectedFrom:
		payload, err := contract.DecodeEvent[expectedFrom](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.DepartureRunway, s.DepartureField = payload.Runway, payload.Field
		// Whatever was seen was the departure before this one.
		s.SeenDeparting = false

	case eventSeenDeparting:
		if _, err := contract.DecodeEvent[seenDeparting](contract.RoleDeparture, event); err != nil {
			return err
		}
		s.SeenDeparting = true

	case "departure.handed_from_sector":
		// Read flight history recorded before intra-facility handoffs were removed.
		payload, err := contract.DecodeEvent[struct {
			Runway     string `json:"runway"`
			AltitudeFt int    `json:"altitudeFt"`
		}](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.Identified = true
		if payload.AltitudeFt > 0 {
			s.ClearedAltitudeFt = payload.AltitudeFt
		}
		if payload.Runway != "" {
			s.DepartureRunway = payload.Runway
		}

	case eventFieldUnavailable:
		payload, err := contract.DecodeEvent[fieldUnavailable](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.LastFieldIssue = payload.Reason

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure = ""
		} else {
			s.LastDeliveryFailure = payload.Reason
		}
		s.separationHeard(payload)
		s.headingHeard(payload)

	case eventSeparationDecided:
		payload, err := contract.DecodeEvent[separationDecision](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.separationDecided(payload)

	case eventSeparationUnsaid:
		payload, err := contract.DecodeEvent[separationUnsaid](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		s.separationUnsaid(payload.ID)

	case eventEmergencyDeclared:
		payload, err := contract.DecodeEvent[emergencyDeclared](contract.RoleDeparture, event)
		if err != nil {
			return err
		}
		emergency := payload.Emergency
		s.Emergency = &emergency

	default:
		return fmt.Errorf("departure: cannot reduce foreign or unknown event %q", event.Kind)
	}
	return nil
}

// facilityWorked is the airport this record is about, recorded when the
// aircraft is first worked on this position's frequency there and again when
// it is on the same position's frequency at another field.
type facilityWorked = contract.FacilityWorked

// handoffWithdrawn is a handoff this position made that no longer names who
// works the aircraft where it is now.
type handoffWithdrawn struct {
	HandoffHz contract.FrequencyHz `json:"handoffHz,omitempty"`
}

// withdrawHandoff forgets a handoff this position made.
func (s *State) withdrawHandoff() {
	s.HandedTo, s.HandedFrequencyHz = "", 0
	s.Handoff, s.HandoffSaid, s.HandoffHz = "", nil, 0
	s.Offers.Transferred()
}
