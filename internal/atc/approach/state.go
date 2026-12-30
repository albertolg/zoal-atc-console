package approach

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	eventSafetyAlert = "approach.safety_alert"
	eventLevelOwed   = "approach.level_owed"
	eventAlertEnded  = "approach.alert_ended"
)

const (
	eventPilotTurnObserved     = "approach.pilot_turn_observed"
	eventFlightSessionEnded    = "approach.flight_session_ended"
	eventFacilityWorked        = "approach.facility_worked"
	eventApproachBriefed       = "approach.approach_briefed"
	eventRadarHandoff          = "approach.radar_handoff"
	eventArrivalHanded         = "approach.arrival_handed"
	eventTurnUnplaced          = "approach.turn_unplaced"
	eventQuestionAnswered      = "approach.question_answered"
	eventQuestionElsewhere     = "approach.question_elsewhere"
	eventQuestionUnanswered    = "approach.question_unanswered"
	eventQuestionRetired       = "approach.question_retired"
	eventQuestionDeferred      = "approach.question_deferred"
	eventQuestionPrepared      = "approach.question_prepared"
	eventRadarContact          = "approach.radar_contact"
	eventIdentificationRefused = "approach.identification_refused"
	eventFieldReported         = "approach.field_reported"
	eventApproachCleared       = "approach.approach_cleared"
	eventAltitudeIssued        = "approach.altitude_issued"
	eventVectorsStarted        = "approach.vectors_started"
	eventRunwayChanged         = "approach.runway_changed"
	eventFieldRunway           = "approach.field_runway"
	eventVectorsAmended        = "approach.vectors_amended"
	eventApproachRefused       = "approach.approach_refused"
	eventTransmissionConfirmed = "approach.transmission_confirmed"
	eventApproachWithdrawn     = "approach.approach_withdrawn"
	eventReadbackRejected      = "approach.readback_rejected"
	eventReadbackOverdue       = "approach.readback_overdue"
	eventTrafficCalled         = "approach.traffic_called"
	eventHandedOff             = "approach.handed_off"
	eventFieldUnavailable      = "approach.field_unavailable"
	eventCoordinationSeen      = "approach.coordination_received"
	eventDeliveryRecorded      = "approach.delivery_recorded"
	eventMissedApproach        = "approach.missed_approach"
	eventEmergencyDeclared     = "approach.emergency_declared"
	eventAltimeterGiven        = "approach.altimeter_given"
	eventLeaderReported        = "approach.leader_reported"
	eventLevelHeld             = "approach.level_held"
	eventAlongFinal            = "approach.along_final"
	eventTurnsNoted            = "approach.not_turned"
	eventLeavingNoted          = "approach.leaving_noted"
	eventWindNoted             = "approach.wind_noted"
	eventApproachRequested     = "approach.approach_requested"
	eventAuthorisationLacking  = "approach.authorisation_lacking"
)

// missedApproach is an arrival that did not land: the approach it was cleared
// for is over, and this position sequences it again. FromTower is the tower
// handing it back, before the pilot has called here.
type missedApproach struct {
	Runway    string `json:"runway,omitempty"`
	FromTower bool   `json:"fromTower,omitempty"`
	// Cancelled is this position ending the approach itself, with a climb
	// away from traffic.
	Cancelled bool `json:"cancelled,omitempty"`
	// Climbing is an aircraft left on the published missed approach, or
	// climbed, until it is above the highest sector altitude.
	Climbing bool `json:"climbing,omitempty"`
}

type emergencyDeclared struct {
	Emergency Emergency `json:"emergency"`
}

// Clearance is the approach this aircraft was cleared for. Kind is "visual" or
// the kind of instrument approach.
type Clearance struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Ident is the published procedure this clearance is for, empty for a
	// visual approach, which is published nowhere.
	Ident  string `json:"ident,omitempty"`
	Runway string `json:"runway"`
	// SpeedKts is a speed restated with the clearance, which cancels any
	// assigned before it (FAA JO 7110.65 5-7-1); zero for none.
	SpeedKts int `json:"speedKts,omitempty"`
	// HeadingDeg is the heading its words turn the aircraft to, for the turn onto
	// final; zero for a clearance with no turn in it.
	HeadingDeg int `json:"headingDeg,omitempty"`
	// Turn is the way its words turn it there; neither for "fly heading".
	Turn contract.TurnDirection `json:"turn,omitempty"`
	// Following is the arrival ahead a visual approach was cleared behind,
	// the pilot having reported it in sight (7-4-3 b); empty for the field.
	Following string `json:"following,omitempty"`
	contract.Phrase
	Heard     bool  `json:"heard,omitempty"`
	ReadBack  bool  `json:"readBack,omitempty"`
	Reminders uint8 `json:"reminders,omitempty"`
	// ReadBackAt is when it was read back; zero in a flight recorded before it was kept.
	ReadBackAt time.Time `json:"approachReadBackAt,omitzero"`
	// Curved is an approach with no straight final, flown from where it is
	// published to begin.
	Curved bool `json:"curved,omitempty"`
	// OffRoute is one that points the aircraft off every published route until
	// it is on the approach: the turn onto final, or direct to From.
	OffRoute bool `json:"offRoute,omitempty"`
	// From is the fix the approach is begun at, where the clearance names one,
	// and FromFt the altitude to cross it at, where it gives one.
	From   string `json:"from,omitempty"`
	FromFt int    `json:"fromFt,omitempty"`
	// Until is the altitude its words keep the aircraft at until it is established, or
	// until the fix they name; nil where they give none.
	Until *contract.Altitude `json:"until,omitempty"`
	// At is when it was decided. One the cockpit has said nothing about for
	// long after that was never heard (unheard).
	At time.Time `json:"at,omitzero"`
}

// levelFt is the level its words send the aircraft to; zero where they give none.
func (c *Clearance) levelFt() int {
	if c.Until != nil {
		return c.Until.Feet
	}
	return c.FromFt
}

// awaited is its transmission while that still wants reading back.
func (c *Clearance) awaited() string {
	if c == nil || c.ReadBack {
		return ""
	}
	return c.ID
}

// Assignment is an instruction this controller gave that is not the approach
// clearance itself: an altitude, and a heading when it is vectoring.
type Assignment struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt"`
	// LevelKept is AltitudeFt carried on from the assignment before, and not said.
	LevelKept  bool `json:"levelKept,omitempty"`
	HeadingDeg int  `json:"headingDeg,omitempty"`
	// HeadingKept is HeadingDeg carried on in the same way.
	HeadingKept bool `json:"headingKept,omitempty"`
	// Turn is the way its words turn the aircraft to HeadingDeg; neither for "fly
	// heading", and for a heading only carried on from the assignment before.
	Turn contract.TurnDirection `json:"turn,omitempty"`
	// SpeedKts is a speed assigned with it, for spacing or to keep the one
	// a published arrival held the aircraft to; zero for none.
	SpeedKts int `json:"speedKts,omitempty"`
	// SpeedResumed is "resume normal speed" or "resume published speed": the
	// speed this position assigned is over (FAA JO 7110.65 5-7-4).
	SpeedResumed bool `json:"speedResumed,omitempty"`
	contract.Phrase
	// Heard is the cockpit saying it played.
	Heard    bool `json:"heard,omitempty"`
	ReadBack bool `json:"readBack,omitempty"`
	// At is when it was given, and HeadingTrueDeg the true heading it turned
	// the aircraft to where it gave one: together they say whether the
	// aircraft has had the time to do what it was told.
	At             time.Time `json:"at"`
	HeadingTrueDeg float64   `json:"headingTrueDeg,omitempty"`
	// Orbit is a three-sixty, which the aircraft is flying until it is back
	// on HeadingTrueDeg.
	Orbit bool `json:"orbit,omitempty"`
	// Expedite is "expedite descent" said with it, for an arrival handed over
	// above the profile to its runway.
	Expedite bool `json:"expedite,omitempty"`
	// Check is the assignment said again to an aircraft not flying it. It is
	// not repeated a second time.
	Check bool `json:"check,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (a *Assignment) awaited() string {
	if a == nil || a.ReadBack {
		return ""
	}
	return a.ID
}

// Vectoring is an arrival being vectored to final for an approach it has not
// been cleared for yet: which approach, so the turn onto final can clear it.
type Vectoring struct {
	Runway     string `json:"runway"`
	Ident      string `json:"ident"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	// Visual is vectors for the visual approach, said as such. The final is
	// still drawn from Ident, the instrument approach a pilot who never sees
	// the field is cleared for instead, so Ident alone cannot say which the
	// pilot was told.
	Visual bool `json:"visual,omitempty"`
	// Base is the turn onto a base leg given, for an aircraft at the end of
	// the downwind still flying away from the field.
	Base bool `json:"base,omitempty"`
	// Corrections counts the headings given to keep a downwind on its way to
	// the point it turns in at.
	Corrections uint8 `json:"corrections,omitempty"`
	// Extensions counts the times the arrival was sent away from the field to
	// lose height before it could be turned in.
	Extensions uint8 `json:"extensions,omitempty"`
	// Orbited is the three-sixty given, at most once, to an arrival still too
	// high once the extensions were spent.
	Orbited bool `json:"orbited,omitempty"`
	// PointedOut is the field given, at most once, by clock and distance to a
	// pilot on vectors for the visual who has not reported it.
	PointedOut   bool      `json:"pointedOut,omitempty"`
	PointedOutAt time.Time `json:"pointedOutAt,omitzero"`
	// InstrumentExpected is the pilot told to expect the instrument approach
	// the final is drawn on, because the field was still not in sight at the
	// base turn (FAA JO 7110.65 4-7-10).
	InstrumentExpected bool `json:"instrumentExpected,omitempty"`
	// LeaderID is the arrival ahead on the same final, called as the traffic
	// to follow and "report it in sight", with its type and when. The pilot
	// reporting it in sight is the other way to a visual (7-4-3 b).
	LeaderID       string    `json:"leaderId,omitempty"`
	LeaderType     string    `json:"leaderType,omitempty"`
	LeaderCalledAt time.Time `json:"leaderCalledAt,omitzero"`
	// Toward is the fix the approach begins at that the aircraft is headed
	// for, where its final curves.
	Toward string `json:"toward,omitempty"`
	// AwayAt is when the arrival was turned for traffic, until it is given its
	// next heading, and AwayFrom the track it was turned for (traffic_turn.go).
	AwayAt   time.Time `json:"awayAt,omitzero"`
	AwayFrom string    `json:"awayFrom,omitempty"`
}

// vectorsAmended is a heading given on vectors already under way: the base
// turn, or a correction to the downwind.
type vectorsAmended struct {
	Base bool `json:"base,omitempty"`
	// Extended is the arrival sent out again to lose height; it will need a
	// base again.
	Extended bool `json:"extended,omitempty"`
	// Again is the vectors begun again, with a downwind or a base, for an
	// arrival the last did not bring onto final.
	Again bool `json:"again,omitempty"`
	// Orbit is a three-sixty to lose height where it is.
	Orbit bool `json:"orbit,omitempty"`
	// PointedOut is the field pointed out, with no heading, at At.
	PointedOut bool      `json:"pointedOut,omitempty"`
	At         time.Time `json:"at,omitzero"`
	// Expected is the instrument approach now to expect, said with the base.
	Expected bool `json:"expected,omitempty"`
	// Leader is the arrival ahead called as the traffic to follow, at At.
	Leader     string `json:"leader,omitempty"`
	LeaderType string `json:"leaderType,omitempty"`
	// Away is the track the arrival was turned clear of, at At. It will need a base
	// again.
	Away string `json:"away,omitempty"`
}

// stillOnBase is whether the arrival is on a base once this is applied: a plain
// correction keeps the one it has.
func (v *vectorsAmended) stillOnBase(state State) bool {
	return v.Base || state.Vectoring != nil && state.Vectoring.Base && !v.Extended && !v.Again && v.Away == ""
}

type altitudeIssued struct {
	Assignment Assignment `json:"assignment"`
}

// State is private to Approach. No other controller may import or decode it.
type State struct {
	// Facility is the airport this record is about. A flight keeps one ID for
	// the whole journey, so the record would otherwise carry over from the
	// field it left to the field it lands at.
	Facility string `json:"facility,omitempty"`
	// Briefed is the approach it was told to expect in visual conditions.
	Briefed *ApproachBriefed `json:"briefed,omitempty"`
	// RadarHandedAt is the field whose Approach a radar position handed the aircraft
	// to, with its identification (position_in_contact.go).
	RadarHandedAt string `json:"radarHandedAt,omitempty"`
	// LevelHeld is an arrival on vectors holding a level above the one it was
	// assigned, and since when.
	LevelHeld *LevelHeld `json:"levelHeld,omitempty"`
	// Wind is what the aircraft was last found flying through, and Straight
	// the heading it has been on since it was last turning.
	Wind     *Wind     `json:"wind,omitempty"`
	Straight *Straight `json:"straight,omitempty"`
	// WantedFt is a level traffic or the ground kept the aircraft from. It is
	// owed, and given without the pilot asking once it is clear.
	WantedFt int `json:"wantedFt,omitempty"`
	// WantedOverGround is set when only the ground ahead keeps WantedFt from
	// it: a descent on the way to an approach, dropped with the clearance for
	// one.
	WantedOverGround bool `json:"wantedOverGround,omitempty"`
	// TerrainAlert is the alert this aircraft was given for the ground, until
	// it has flown clear of it.
	TerrainAlert *TerrainAlert `json:"terrainAlert,omitempty"`
	// AlertedTracks are the aircraft this one has had a safety alert about, so
	// one encounter is one alert.
	AlertedTracks []string `json:"alertedTracks,omitempty"`
	// UrgentTracks are those of them the alert was urgent about (2-1-6). An
	// encounter first worked by stopping short or calling the traffic may
	// still get one urgent alert.
	UrgentTracks []string `json:"urgentTracks,omitempty"`
	// UnplayedAlerts are the urgent alerts the cockpit did not play, until one
	// for the same traffic plays or the encounter is over.
	UnplayedAlerts []unplayedAlert `json:"unplayedAlerts,omitempty"`
	// AltimeterGiven is an arrival that has had the field's altimeter.
	AltimeterGiven bool `json:"altimeterGiven,omitempty"`
	// AlertedAt is when the latest alert was given.
	AlertedAt time.Time `json:"alertedAt"`
	// ClimbedAt is when it was last climbed for traffic level with it.
	ClimbedAt time.Time `json:"climbedAt,omitzero"`
	// TurnedAt is when it was last turned for traffic, and TurnsAway how often.
	TurnedAt  time.Time `json:"turnedAt,omitzero"`
	TurnsAway uint8     `json:"turnsAway,omitempty"`
	// AlongFinal is an arrival on a final or about to be, and LeftFinalAt when it
	// last left one.
	AlongFinal  bool      `json:"alongFinal,omitempty"`
	LeftFinalAt time.Time `json:"leftFinalAt,omitzero"`
	// NotTurned is why it was last not turned for each aircraft it is foreseen to
	// lose separation with (not_turned.go).
	NotTurned []notTurned `json:"notTurned,omitempty"`
	// Assigned is the latest altitude, heading or speed instruction.
	Assigned      *Assignment `json:"assigned,omitempty"`
	SchemaVersion uint16      `json:"schemaVersion"`
	// Asking is the transmission this controller heard, could not place, and
	// stood the pilot by about. The words are kept because answering them
	// takes tens of seconds and happens in a later activation.
	Asking     *answer.Question `json:"asking,omitempty"`
	PilotTurns uint64           `json:"pilotTurns"`
	LastIntent string           `json:"lastIntent,omitempty"`
	// AlsoHeard is what the last transmission said besides the act that was
	// answered.
	AlsoHeard []string `json:"alsoHeard,omitempty"`

	Identified bool `json:"identified,omitempty"`
	// Transit is the facility at which this aircraft is passing through rather
	// than arriving: cleared or filed to somewhere this position does not
	// work, or handed here by a departure position. It is never sequenced
	// there.
	Transit string `json:"transit,omitempty"`
	// HandedArrival is the arrival the centre said it cleared the aircraft for
	// when it handed it here, and HandedArrivalAt the facility it handed it
	// to. It is preferred to the filed route's arrival, because a centre
	// assigns the arrival that serves the runway in use.
	HandedArrival   string `json:"handedArrival,omitempty"`
	HandedArrivalAt string `json:"handedArrivalAt,omitempty"`
	// ReportedAltitudeFt is what the pilot said they were descending to. It is
	// somebody else's assignment, kept apart from anything this controller did.
	ReportedAltitudeFt int `json:"reportedAltitudeFt,omitempty"`
	// Runway is where the arrival says it is going, which is what a visual
	// approach clearance names.
	Runway string `json:"runway,omitempty"`
	// FieldRunway is the runway the field was landing when this position chose
	// Runway for the arrival, and empty when Runway is the one the pilot asked
	// for. Only a runway chosen for the field follows a change of the runway
	// in use.
	FieldRunway string `json:"fieldRunway,omitempty"`
	// Unheard is what this position said of its own accord, until the cockpit
	// says it played. OwedSince is when the first of a run of instructions
	// that went out of date unsaid was decided (stale_decisions.go).
	Unheard   []radarDecision `json:"unheard,omitempty"`
	OwedSince time.Time       `json:"owedSince,omitzero"`
	// Answered is the last instruction given in answer to the pilot, until word
	// of it comes, with the record to go back to if it never reached them.
	Answered *radarDecision `json:"answered,omitempty"`
	// Unplayed counts the instructions in a row that did not reach the
	// cockpit, up to maxUnplayed.
	Unplayed uint8 `json:"unplayed,omitempty"`
	// TriedAt is when a cockpit that played none of those was last tried
	// (leftAlone).
	TriedAt time.Time `json:"triedAt,omitzero"`
	// FieldInSight is the pilot's own report, and 7-4-3 will not let a visual
	// approach be issued without it.
	FieldInSight bool `json:"fieldInSight,omitempty"`

	Approach *Clearance `json:"approach,omitempty"`
	// Reminding is the last reminder about the approach clearance, until word of it comes
	// (reminder.go).
	Reminding *Reminder `json:"reminding,omitempty"`
	// Withdrawn is a visual approach clearance the pilot never heard, owed to
	// them again, and Resaid how many times one has been said again.
	Withdrawn *Clearance `json:"withdrawn,omitempty"`
	Resaid    uint8      `json:"resaid,omitempty"`
	// GivenUp is the last approach clearance taken back as never heard. On a busy
	// channel it can still be said (coordination.go, heardAfterAll).
	GivenUp *Clearance `json:"givenUp,omitempty"`
	// Leaving is an arrival cleared for its approach seen flying away from it, and
	// Cancelled how many clearances were cancelled for that (not_joining.go).
	Leaving   *Leaving `json:"leaving,omitempty"`
	Cancelled uint8    `json:"cancelled,omitempty"`
	// SpeedKts is the speed this position has assigned and not ended: on the
	// arrival, on vectors, or restated with the approach clearance. A new
	// speed is only ever lower, because adjustments that alternately slow
	// and speed an aircraft up are what 5-7-1 says to avoid.
	SpeedKts int `json:"speedKts,omitempty"`
	// SpeedAt is when SpeedKts was given, so a speed stands for a while before
	// it is ended (speedStandsFor).
	SpeedAt time.Time `json:"speedAt"`
	// Vectoring is the approach an arrival is being vectored for, until the
	// turn onto final clears it.
	Vectoring *Vectoring `json:"vectoring,omitempty"`
	// OffArrival is an arrival whose vectors a change of runway ended. They had taken
	// it off its published arrival, so it is not left to fly that until it is near.
	OffArrival bool `json:"offArrival,omitempty"`

	HandedTo string `json:"handedTo,omitempty"`
	// HandedFrequencyHz is the channel the aircraft was told to contact, so
	// a pilot still calling here hears it again.
	HandedFrequencyHz contract.FrequencyHz `json:"handedFrequencyHz,omitempty"`
	// Offers is this position's side of the handoff protocol.
	Offers contract.HandoffOffers `json:"offers"`
	// Emergency is the emergency this aircraft is in, once declared.
	Emergency *Emergency `json:"emergency,omitempty"`
	// MissedPending is a missed approach the tower handed back before the
	// pilot has called here about it.
	MissedPending bool `json:"missedPending,omitempty"`
	// BrokenOff is an approach this position cancelled with a climb away from
	// traffic, and has not yet given anything in place of.
	BrokenOff bool `json:"brokenOff,omitempty"`
	// OnMissed is an aircraft not to be turned off the published missed
	// approach yet.
	OnMissed bool `json:"onMissed,omitempty"`
	// Requested is the approach the pilot asked for by name.
	Requested *Requested `json:"requested,omitempty"`
	// Unauthorised is an aircraft not to be put on an approach that needs
	// special authorisation: its pilot has none, or nothing published led onto
	// the approach from where it was.
	Unauthorised  bool     `json:"unauthorised,omitempty"`
	TrafficCalled uint8    `json:"trafficCalled,omitempty"`
	CalledTracks  []string `json:"calledTracks,omitempty"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
	LastFieldIssue      string `json:"lastFieldIssue,omitempty"`
}

func (s *State) Called(trackID string) bool {
	return slices.Contains(s.CalledTracks, trackID)
}

func initialState() State { return State{SchemaVersion: stateSchema} }

func encodeState(state State) json.RawMessage {
	return contract.EncodeState(contract.RoleApproach, state)
}

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleApproach, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

type pilotTurnObserved = contract.TurnObserved
type radarContact struct {
	DistanceNM float64 `json:"distanceNm"`
	Bearing    string  `json:"bearing,omitempty"`
	AltitudeFt int     `json:"altitudeFt,omitempty"`
	Runway     string  `json:"runway,omitempty"`
	// FieldRunway is set when Runway was the field's rather than the pilot's.
	FieldRunway string `json:"fieldRunway,omitempty"`
}

// runwayChanged is the field changing its runway in use under an arrival this
// position chose the runway for. It also ends the vectors to the old final.
type runwayChanged struct {
	From   string `json:"from"`
	Runway string `json:"runway"`
}

// runwayChosen is this position choosing the field's runway for an arrival
// that named none.
type runwayChosen struct {
	Runway string `json:"runway"`
}
type identificationRefused struct {
	Reason     string  `json:"reason"`
	ReportedNM float64 `json:"reportedNm,omitempty"`
	ObservedNM float64 `json:"observedNm,omitempty"`
}
type vectorsStarted struct {
	Vectoring Vectoring `json:"vectoring"`
}

type approachCleared struct {
	Clearance Clearance `json:"clearance"`
	// Again is a clearance said once more because the first never reached
	// the cockpit.
	Again bool `json:"again,omitempty"`
}

// leaderReported is the pilot reporting the arrival ahead in sight.
type leaderReported struct {
	TrackID string `json:"trackId"`
}

type fieldReported struct {
	Runway string `json:"runway,omitempty"`
}
type approachRefused struct {
	Runway string `json:"runway,omitempty"`
	Reason string `json:"reason"`
}
type transmissionConfirmed struct {
	ID       string    `json:"id"`
	ReadBack bool      `json:"readBack,omitempty"`
	At       time.Time `json:"at,omitzero"`
}
type approachWithdrawn struct {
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
type trafficCalled struct {
	TrackID    string  `json:"trackId"`
	Clock      int     `json:"clock"`
	DistanceNM float64 `json:"distanceNm"`
}
type handedOff struct {
	To          contract.Role        `json:"to"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
}
type fieldUnavailable struct {
	Airport string `json:"airport,omitempty"`
	Reason  string `json:"reason"`
}
type coordinationSeen struct {
	Kind string `json:"kind"`
}
type deliveryRecorded struct {
	TransmissionID string `json:"transmissionId,omitempty"`
	Delivered      bool   `json:"delivered"`
	Reason         string `json:"reason,omitempty"`
	// At is when it played.
	At time.Time `json:"at,omitzero"`
}

// flightSessionEnded carries nothing: everything about the session is
// forgotten.
type flightSessionEnded struct{}

// forgetOwedOverGround drops a descent the ground was holding: an approach
// clearance carries its own altitudes, and a missed approach climbs.
func (s *State) forgetOwedOverGround() {
	if s.WantedOverGround {
		s.WantedFt, s.WantedOverGround = 0, false
	}
}

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	switch event.Kind {
	case eventFacilityWorked:
		payload, err := contract.DecodeEvent[facilityWorked](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if s.Facility != "" && s.Facility != payload.Facility {
			// Another airport's position. Everything remembered was about the
			// field the aircraft left, except a transit or an arrival handed
			// to this one before the pilot called it.
			transit := s.Transit
			arrival, arrivalAt := s.HandedArrival, s.HandedArrivalAt
			radarHanded := s.RadarHandedAt
			*s = State{SchemaVersion: s.SchemaVersion}
			if transit == payload.Facility {
				s.Transit = transit
			}
			if arrivalAt == payload.Facility {
				s.HandedArrival, s.HandedArrivalAt = arrival, arrivalAt
			}
			if radarHanded == payload.Facility {
				s.RadarHandedAt = radarHanded
			}
		}
		s.Facility = payload.Facility

	case eventApproachBriefed:
		payload, err := contract.DecodeEvent[ApproachBriefed](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Briefed = &payload

	case eventRadarHandoff:
		payload, err := contract.DecodeEvent[radarHandoff](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.RadarHandedAt = payload.Facility

	case eventArrivalHanded:
		payload, err := contract.DecodeEvent[arrivalHanded](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.HandedArrival, s.HandedArrivalAt = payload.Arrival, payload.Facility

	case eventPassingThrough:
		payload, err := contract.DecodeEvent[passingThrough](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Transit = payload.Facility

	case eventFlightSessionEnded:
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleApproach, event); err != nil {
			return err
		}
		// A new session in the same airframe is a different journey. The whole
		// state is reset rather than chosen fields, so a field added later
		// cannot leak into it.
		*s = State{SchemaVersion: s.SchemaVersion}

	case eventLanded:
		// Built from what is kept, so a field added later is dropped by
		// default. A question the pilot was stood by for is still owed an
		// answer, and an emergency is not over for being on the ground.
		*s = State{
			SchemaVersion: s.SchemaVersion, Facility: s.Facility, Asking: s.Asking,
			PilotTurns: s.PilotTurns, LastIntent: s.LastIntent, AlsoHeard: s.AlsoHeard,
			Emergency: s.Emergency,
		}

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		s.AlsoHeard = payload.Also

	case eventRadarContact:
		payload, err := contract.DecodeEvent[radarContact](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Identified = true
		if s.HandedTo == string(contract.RoleGround) {
			// Landed, sent to Ground, and back in the air as an arrival.
			s.HandedTo, s.HandedFrequencyHz = "", 0
		}
		if payload.AltitudeFt > 0 {
			s.ReportedAltitudeFt = payload.AltitudeFt
		}
		if payload.Runway != "" {
			s.Runway, s.FieldRunway = payload.Runway, payload.FieldRunway
		}

	case eventRunwayChanged:
		payload, err := contract.DecodeEvent[runwayChanged](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Runway, s.FieldRunway = payload.Runway, payload.Runway
		s.OffArrival = s.OffArrival || s.Vectoring != nil
		s.Vectoring = nil

	case eventFieldRunway:
		payload, err := contract.DecodeEvent[runwayChosen](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Runway, s.FieldRunway = payload.Runway, payload.Runway

	case eventIdentificationRefused:
		if _, err := contract.DecodeEvent[identificationRefused](contract.RoleApproach, event); err != nil {
			return err
		}

	case eventVectorsAmended:
		payload, err := contract.DecodeEvent[vectorsAmended](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if s.Vectoring != nil {
			if payload.Leader == "" && !payload.PointedOut {
				// Any other heading ends a turn for traffic.
				s.Vectoring.AwayAt, s.Vectoring.AwayFrom = time.Time{}, ""
			}
			switch {
			case payload.Away != "":
				s.Vectoring.Base = false
				s.Vectoring.AwayAt, s.Vectoring.AwayFrom = payload.At, payload.Away
				s.TurnedAt = payload.At
				s.TurnsAway++
			case payload.Leader != "":
				s.Vectoring.LeaderID, s.Vectoring.LeaderType = payload.Leader, payload.LeaderType
				s.Vectoring.LeaderCalledAt = payload.At
			case payload.PointedOut:
				s.Vectoring.PointedOut, s.Vectoring.PointedOutAt = true, payload.At
			case payload.Orbit:
				s.Vectoring.Orbited = true
			case payload.Again:
				s.Vectoring.Base, s.Vectoring.Corrections = payload.Base, 0
			case payload.Extended:
				s.Vectoring.Base = false
				s.Vectoring.Extensions++
			case payload.Base:
				s.Vectoring.Base = true
				s.Vectoring.InstrumentExpected = s.Vectoring.InstrumentExpected || payload.Expected
			case payload.Expected:
				s.Vectoring.InstrumentExpected = true
			default:
				s.Vectoring.Corrections++
			}
		}

	case eventVectorsStarted:
		payload, err := contract.DecodeEvent[vectorsStarted](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		vectoring := payload.Vectoring
		s.Vectoring, s.OffArrival = &vectoring, false
		s.GivenUp = nil
		s.Runway = vectoring.Runway
		s.keepFieldRunway()
		s.MissedPending, s.BrokenOff, s.OnMissed = false, false, false

	case "approach.taken_back":
		// Read flight history recorded before intra-facility handoffs were removed.
		if _, err := contract.DecodeEvent[struct{}](contract.RoleApproach, event); err != nil {
			return err
		}
		s.HandedTo, s.HandedFrequencyHz = "", 0

	case "approach.vectors_taken_over":
		payload, err := contract.DecodeEvent[struct {
			Vectors struct {
				Vectoring
				SpeedKts int `json:"speedKts"`
			} `json:"vectoring"`
			Assignment *Assignment `json:"assignment"`
		}](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		vectoring := payload.Vectors.Vectoring
		s.Vectoring = &vectoring
		if vectoring.Runway != "" {
			s.Runway = vectoring.Runway
			s.keepFieldRunway()
		}
		if payload.Assignment != nil {
			assigned := *payload.Assignment
			s.Assigned = &assigned
		}
		s.SpeedKts = payload.Vectors.SpeedKts

	case eventSafetyAlert:
		payload, err := contract.DecodeEvent[safetyAlert](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if !slices.Contains(s.AlertedTracks, payload.TrackID) {
			s.AlertedTracks = append(s.AlertedTracks, payload.TrackID)
		}
		if payload.urgent() {
			s.UrgentTracks = append(s.UrgentTracks, payload.TrackID)
		}
		s.AlertedAt = payload.At
		if payload.FromLevel {
			s.ClimbedAt = payload.At
		}

	case eventAltimeterGiven:
		if _, err := contract.DecodeEvent[altimeterGiven](contract.RoleApproach, event); err != nil {
			return err
		}
		s.AltimeterGiven = true

	case eventAlertEnded:
		payload, err := contract.DecodeEvent[alertEnded](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		kept := s.AlertedTracks[:0]
		for _, trackID := range s.AlertedTracks {
			if trackID != payload.TrackID {
				kept = append(kept, trackID)
			}
		}
		s.AlertedTracks = kept
		urgent := s.UrgentTracks[:0]
		for _, trackID := range s.UrgentTracks {
			if trackID != payload.TrackID {
				urgent = append(urgent, trackID)
			}
		}
		s.UrgentTracks = urgent
		s.alertPlayed(payload.TrackID)

	case eventLevelOwed:
		payload, err := contract.DecodeEvent[levelOwed](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.WantedFt, s.WantedOverGround = payload.AltitudeFt, payload.Ground

	case eventAltitudeIssued:
		payload, err := contract.DecodeEvent[altitudeIssued](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		assigned := payload.Assignment
		s.Assigned = &assigned
		switch {
		case assigned.SpeedResumed:
			s.SpeedKts, s.SpeedAt = 0, time.Time{}
		case assigned.SpeedKts > 0:
			s.SpeedKts, s.SpeedAt = assigned.SpeedKts, assigned.At
		}
		if s.WantedFt != 0 && assigned.AltitudeFt == s.WantedFt {
			s.WantedFt, s.WantedOverGround = 0, false
		}

	case eventApproachCleared:
		payload, err := contract.DecodeEvent[approachCleared](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		clearance := payload.Clearance
		s.Approach = &clearance
		s.BrokenOff, s.OnMissed = false, false
		s.forgetOwedOverGround()
		if feet := clearance.levelFt(); feet > 0 && s.WantedFt >= feet {
			// It goes lower than what was owed.
			s.WantedFt = 0
		}
		s.Runway = clearance.Runway
		s.keepFieldRunway()
		s.Withdrawn, s.GivenUp, s.Leaving = nil, nil, nil
		s.OffArrival = false
		s.OwedSince = time.Time{}
		if payload.Again {
			s.Resaid++
		}
		// The clearance cancels every speed said before it; the one it
		// restates is the one in force (5-7-1).
		s.SpeedKts = clearance.SpeedKts
		// The clearance carries its own altitude and heading, so the vectors
		// that led to it are done. So is a descent not yet read back: left
		// outstanding, it would take the clearance's readback for its own.
		s.Vectoring = nil
		if s.Assigned != nil && (s.Assigned.HeadingDeg != 0 || !s.Assigned.ReadBack) {
			s.Assigned = nil
		}

	case eventApproachRequested:
		payload, err := contract.DecodeEvent[Requested](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Requested, s.Unauthorised = &payload, false

	case eventAuthorisationLacking:
		if _, err := contract.DecodeEvent[authorisationLacking](contract.RoleApproach, event); err != nil {
			return err
		}
		s.Requested, s.Vectoring, s.Unauthorised = nil, nil, true
		if s.Approach != nil && s.Approach.Ident != "" {
			s.Approach = nil
		}

	case eventApproachRefused:
		if _, err := contract.DecodeEvent[approachRefused](contract.RoleApproach, event); err != nil {
			return err
		}

	case eventLevelHeld:
		payload, err := contract.DecodeEvent[levelHeld](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if payload.AltitudeFt == 0 {
			s.LevelHeld = nil
		} else {
			s.LevelHeld = &LevelHeld{AltitudeFt: payload.AltitudeFt, Since: payload.At}
		}

	case eventWindNoted:
		payload, err := contract.DecodeEvent[windNoted](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if payload.Straight != nil {
			s.Straight = payload.Straight
		}
		if payload.Wind != nil {
			s.Wind = payload.Wind
		}

	case eventLeavingNoted:
		payload, err := contract.DecodeEvent[leavingNoted](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Leaving = payload.Leaving

	case eventAlongFinal:
		payload, err := contract.DecodeEvent[alongFinal](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.noteAlong(payload)

	case eventTurnsNoted:
		payload, err := contract.DecodeEvent[turnsNoted](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.noteTurns(payload)

	case eventLeaderReported:
		if _, err := contract.DecodeEvent[leaderReported](contract.RoleApproach, event); err != nil {
			return err
		}

	case eventFieldReported:
		if _, err := contract.DecodeEvent[fieldReported](contract.RoleApproach, event); err != nil {
			return err
		}
		// Only the pilot's own report sets this: 7-4-3 requires them to have
		// the airport in sight.
		s.FieldInSight = true

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if s.Assigned != nil && s.Assigned.ID == payload.ID && payload.ReadBack {
			s.Assigned.ReadBack = true
		}
		if s.Approach != nil && s.Approach.ID == payload.ID {
			s.Approach.Heard = true
			s.Approach.Reminders = 0
			s.markerDone(payload.ID)
			if payload.ReadBack {
				s.Approach.ReadBack, s.Approach.ReadBackAt = true, payload.At
			}
		}

	case eventApproachWithdrawn:
		payload, err := contract.DecodeEvent[approachWithdrawn](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if s.Approach != nil && s.Approach.ID == payload.ID && payload.Reason == reasonNotJoining {
			s.Approach, s.Leaving = nil, nil
			s.Cancelled++
		} else if s.Approach != nil && s.Approach.ID == payload.ID && payload.Reason == reasonUnable {
			// They heard it. What they reported stands, and nothing is said again.
			s.Approach, s.Leaving = nil, nil
		} else if s.Approach != nil && s.Approach.ID == payload.ID {
			// They never heard it, so they are not cleared for anything.
			gone := *s.Approach
			s.GivenUp = &gone
			if gone.Kind == "visual" && gone.HeadingDeg == 0 {
				// Their report of the field stands, so the clearance is still
				// owed to them. One with a turn in it is not said again as it was,
				// because the turn was from where they were then: the next report
				// decides (clearVisualWhenClose, startVectors).
				withdrawn := *s.Approach
				s.Withdrawn = &withdrawn
			}
			s.Approach = nil
			decision, waiting := s.unsettled(payload.ID)
			if waiting && gone.Kind != "visual" && s.Vectoring == nil {
				// It is still flying the vectors the clearance ended.
				s.Vectoring = decision.Before.Vectoring
				if s.Assigned == nil {
					s.Assigned = decision.Before.Assigned
				}
			}
			if waiting && s.lastInstructed(decision) {
				// It is still in line, and will be dropped there. The next one goes
				// where it was: at the back of a long line each would be taken back
				// before it was reached, and none ever said.
				s.OwedSince = decision.Since
			} else if dropped := (radarDecision{At: gone.At}); !waiting && payload.Reason == contract.DeliveryStale && s.lastInstructed(dropped) {
				// Dropped when its turn came. What replaces it has waited as long, and
				// it does not count as said to a cockpit that did not play it.
				s.OwedSince = gone.At
				s.Resaid -= min(s.Resaid, 1)
			}
		}

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleApproach, event); err != nil {
			return err
		}

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if s.Approach != nil && s.Approach.ID == payload.ID {
			s.Approach.Reminders++
		}

	case eventReminderDecided:
		payload, err := contract.DecodeEvent[Reminder](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Reminding = &payload

	case eventReminderSettled:
		payload, err := contract.DecodeEvent[reminderSettled](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.reminderSettled(payload)

	case eventTrafficCalled:
		payload, err := contract.DecodeEvent[trafficCalled](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.TrafficCalled++
		if !s.Called(payload.TrackID) {
			s.CalledTracks = append(s.CalledTracks, payload.TrackID)
		}

	case eventHandedOff:
		payload, err := contract.DecodeEvent[handedOff](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.HandedTo = string(payload.To)
		s.HandedFrequencyHz = payload.FrequencyHz
		s.Offers.Transferred()

	case eventHandoffOffered:
		payload, err := contract.DecodeEvent[contract.PendingOffer](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Offers.Offered(payload)

	case eventHandoffAnswered:
		payload, err := contract.DecodeEvent[contract.HandoffAnswered](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Offers.Answered(payload)

	case eventFieldUnavailable:
		payload, err := contract.DecodeEvent[fieldUnavailable](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.LastFieldIssue = payload.Reason

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure, s.Unplayed, s.TriedAt = "", 0, time.Time{}
			if s.Assigned != nil && s.Assigned.ID == payload.TransmissionID {
				s.Assigned.Heard = true
				if payload.At.After(s.Assigned.At) {
					// The time to do it runs from when it was heard. Counted
					// from the decision, a transmission that waited would make
					// the aircraft look late before it had begun to turn.
					s.Assigned.At = payload.At
				}
			}
		} else {
			s.LastDeliveryFailure = payload.Reason
		}
		if decision, found := s.unsettled(payload.TransmissionID); found &&
			!payload.Delivered && goneBackOn(decision, payload.Reason) {
			// eventUnsaid follows and settles it.
			if payload.Reason != contract.DeliveryStale && s.Unplayed < maxUnplayed {
				s.Unplayed++
				if s.silent() {
					s.TriedAt = payload.At
				}
			}
		} else if decision, found := s.settle(payload.TransmissionID); found && payload.Delivered {
			s.alertPlayed(decision.UrgentTrack)
		}

	case eventRadarDecided:
		payload, err := contract.DecodeEvent[radarDecision](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.decided(payload)

	case eventTriedAgain:
		payload, err := contract.DecodeEvent[triedAgain](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.TriedAt = payload.At

	case eventAnswered:
		payload, err := contract.DecodeEvent[radarDecision](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.Answered = &payload

	case eventUnsaid:
		payload, err := contract.DecodeEvent[unsaid](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		s.unsay(payload)

	case eventTerrainAlert:
		payload, err := contract.DecodeEvent[terrainAlerted](contract.RoleApproach, event)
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

	case eventMissedApproach:
		payload, err := contract.DecodeEvent[missedApproach](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		// The approach is over. Nothing cleared for it stands, nobody else has
		// the aircraft, and what was assigned on the way to it is gone. The
		// channel goes with the handoff, so the menu does not offer a Tower
		// that has handed the aircraft back.
		s.GivenUp = nil
		s.OnMissed = payload.Climbing || payload.FromTower && s.Approach != nil && s.Approach.Curved
		s.Approach, s.Vectoring, s.Assigned, s.HandedTo, s.HandedFrequencyHz = nil, nil, nil, "", 0
		s.SpeedKts = 0
		s.forgetOwedOverGround()
		// The field was in sight for the approach that is over. Kept, it would
		// clear the visual again during the climb-out.
		s.FieldInSight, s.Briefed = false, nil
		s.MissedPending, s.BrokenOff = payload.FromTower, payload.Cancelled
		if payload.Runway != "" {
			s.Runway = payload.Runway
			s.keepFieldRunway()
		}

	case eventEmergencyDeclared:
		payload, err := contract.DecodeEvent[emergencyDeclared](contract.RoleApproach, event)
		if err != nil {
			return err
		}
		emergency := payload.Emergency
		if s.Emergency != nil && emergency.Problem == "" {
			emergency.Problem = s.Emergency.Problem
		}
		s.Emergency = &emergency

	default:
		return fmt.Errorf("approach: cannot reduce foreign or unknown event %q", event.Kind)
	}
	return nil
}

// facilityWorked is the airport this record is about, recorded when the
// aircraft is first worked on this position's frequency there and again when
// it is on the same position's frequency at another field.
type facilityWorked = contract.FacilityWorked

// arrivalHanded is the arrival a centre said the aircraft was cleared for when
// it handed it to this facility.
type arrivalHanded struct {
	Facility string `json:"facility"`
	Arrival  string `json:"arrival"`
}

// keepFieldRunway clears FieldRunway when Runway is no longer the runway the
// field was landing, so a pilot who asked for another keeps it.
func (s *State) keepFieldRunway() {
	if s.FieldRunway != "" && contract.NormalizeRunway(s.FieldRunway) != contract.NormalizeRunway(s.Runway) {
		s.FieldRunway = ""
	}
}
