package center

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	eventPilotTurnObserved     = "center.pilot_turn_observed"
	eventFlightSessionEnded    = "center.flight_session_ended"
	eventClearanceWorked       = "center.clearance_worked"
	eventTurnUnplaced          = "center.turn_unplaced"
	eventQuestionAnswered      = "center.question_answered"
	eventQuestionElsewhere     = "center.question_elsewhere"
	eventQuestionUnanswered    = "center.question_unanswered"
	eventQuestionRetired       = "center.question_retired"
	eventQuestionDeferred      = "center.question_deferred"
	eventQuestionPrepared      = "center.question_prepared"
	eventQuestionInquired      = "center.question_inquired"
	eventQuestionLookedUp      = "center.question_looked_up"
	eventQuestionWaiting       = "center.question_waiting"
	eventRadarContact          = "center.radar_contact"
	eventRouteAsked            = "center.route_asked"
	eventAnswerSettled         = "center.answer_settled"
	eventAltitudeIssued        = "center.altitude_issued"
	eventAltitudeRefused       = "center.altitude_refused"
	eventSafetyAlert           = "center.safety_alert"
	eventAlertEnded            = "center.alert_ended"
	eventLevelOwed             = "center.level_owed"
	eventLevelReached          = "center.level_reached"
	eventAltitudeQueried       = "center.altitude_queried"
	eventAltimeterQueried      = "center.altimeter_queried"
	eventTransmissionConfirmed = "center.transmission_confirmed"
	eventAltitudeWithdrawn     = "center.altitude_withdrawn"
	eventRouteWithdrawn        = "center.route_withdrawn"
	eventReadbackRejected      = "center.readback_rejected"
	eventReadbackOverdue       = "center.readback_overdue"
	eventTrafficCalled         = "center.traffic_called"
	eventHandedOff             = "center.handed_off"
	eventHandoffRepeated       = "center.handoff_repeated"
	eventHandoffSettled        = "center.handoff_settled"
	eventHandoffWithdrawn      = "center.handoff_withdrawn"
	eventEmergencyDeclared     = "center.emergency_declared"
	eventDescentQueried        = "center.descent_queried"
	eventVectorTaken           = "center.vector_taken"
	eventVectorEnded           = "center.vector_ended"
	eventArrivalCleared        = "center.arrival_cleared"
	eventDirectCleared         = "center.direct_cleared"
	eventDirectRefused         = "center.direct_refused"
	eventCoordinationSeen      = "center.coordination_received"
	eventHandoffReceived       = "center.handoff_received"
	eventLevelHanded           = "center.level_handed"
	eventNoContactCalled       = "center.no_contact_called"
	eventDeliveryRecorded      = "center.delivery_recorded"
	eventTransmitted           = "center.transmitted"
	eventDeviationApproved     = "center.deviation_approved"
	eventDeviationRefused      = "center.deviation_refused"
	eventDeviationEnded        = "center.deviation_ended"
	eventTerrainAlert          = "center.terrain_alert"
	eventTerrainUnheard        = "center.terrain_alert_unheard"
	eventTerrainAnswered       = "center.terrain_alert_answered"
	eventTerrainCleared        = "center.terrain_cleared"
)

// Assignment is an altitude this controller assigned, and how sure it is that
// the aircraft received it.
type Assignment struct {
	ID         string `json:"id"`
	AltitudeFt int    `json:"altitudeFt"`
	contract.Phrase
	Heard     bool  `json:"heard,omitempty"`
	ReadBack  bool  `json:"readBack,omitempty"`
	Reminders uint8 `json:"reminders,omitempty"`
	// Crossing is the fix the level is to be reached at, where it was given
	// as a crossing restriction.
	Crossing string `json:"crossing,omitempty"`
	// At is when it was issued, where the issuing path recorded it.
	At time.Time `json:"at"`
	// Lowered is a level the aircraft was brought down to for its destination
	// or because the pilot asked for it, so the level on its strip is behind it.
	Lowered bool `json:"lowered,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (a *Assignment) awaited() string {
	if a == nil || a.ReadBack {
		return ""
	}
	return a.ID
}

// Instruction is a transmission this position issued and wants back, where
// it is not a level.
type Instruction struct {
	ID string `json:"id"`
	contract.Phrase
	Heard    bool `json:"heard,omitempty"`
	ReadBack bool `json:"readBack,omitempty"`
	// At is when it was issued.
	At time.Time `json:"at"`
	// Elements is what it told the aircraft to do, for saying it again to a pilot
	// who may never have heard it.
	Elements []contract.Element `json:"elements,omitempty"`
	// Reminders is how many times it was said again, until it is known to have
	// been heard.
	Reminders uint8 `json:"reminders,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (i *Instruction) awaited() string {
	if i == nil || i.ReadBack {
		return ""
	}
	return i.ID
}

// State is private to Center. No other controller may import or decode it.
type State struct {
	// OnVector is an aircraft this position has on a heading rather than on its
	// route: handed over on one, or reporting one when it checked in. This
	// position has to put it back on the route.
	OnVector *OnVector `json:"onVector,omitempty"`
	// Emergency is the emergency this aircraft is in, once declared.
	Emergency *Emergency `json:"emergency,omitempty"`
	// Clearance is the clearance this record is about, from the strip Delivery
	// posted. A flight keeps one ID for every journey it flies, and an en-route
	// position's record carries on across centres within one, so neither the
	// flight nor the airspace says when a journey ended. A new clearance does.
	Clearance     string `json:"clearance,omitempty"`
	SchemaVersion uint16 `json:"schemaVersion"`
	// Asking is the transmission this controller heard, could not place, and
	// told the pilot to stand by about. The words are kept because a later
	// activation answers them.
	Asking     *answer.Question `json:"asking,omitempty"`
	PilotTurns uint64           `json:"pilotTurns"`
	LastIntent string           `json:"lastIntent,omitempty"`
	// AlsoHeard is what the last transmission said besides the act that was
	// answered.
	AlsoHeard []string `json:"alsoHeard,omitempty"`

	Identified bool `json:"identified,omitempty"`
	// IdentifiedBy is the position that said "radar contact". Every centre a
	// flight crosses shares this state, so Identified alone does not say which
	// of them did.
	IdentifiedBy string `json:"identifiedBy,omitempty"`
	// Contact and RouteAsked are what the pilot was told and has not been heard to
	// have heard (unsaid.go).
	Contact    *contactSaid `json:"contact,omitempty"`
	RouteAsked *routeAsked  `json:"routeAsked,omitempty"`
	// ReportedAltitudeFt is the level the pilot said they were at or going to,
	// or the one Departure said they were. It is not an assignment this
	// controller made, and it is kept apart from one.
	ReportedAltitudeFt int `json:"reportedAltitudeFt,omitempty"`
	// ReportedFromFt is where the aircraft was then, which tells a level it was
	// passing from one it was going to (standing_level.go).
	ReportedFromFt int `json:"reportedFromFt,omitempty"`

	Assigned *Assignment `json:"assigned,omitempty"`
	// WantedFt is a level the aircraft asked for, or filed, that traffic kept
	// it from being given. It is owed: this position gives it once the traffic
	// is clear, without the pilot having to ask again.
	WantedFt int `json:"wantedFt,omitempty"`
	// WantedOverGround is WantedFt held by high ground rather than by traffic:
	// the rest of a descent, given once the aircraft is past it.
	WantedOverGround bool `json:"wantedOverGround,omitempty"`
	// AlertedTracks are the aircraft this one has had a safety alert about, so
	// one encounter is one alert.
	AlertedTracks []string `json:"alertedTracks,omitempty"`
	// AlertedAt is when the last of them was said (alertHold).
	AlertedAt time.Time `json:"alertedAt,omitzero"`
	// UrgentTracks are those of them alerted about for unsafe proximity
	// (2-1-6). One kept apart with an ordinary instruction first may still be
	// alerted about, once, if that did not do it.
	UrgentTracks []string `json:"urgentTracks,omitempty"`
	// TerrainAlert is the alert this aircraft was given for the ground, until it
	// is clear of it.
	TerrainAlert *TerrainAlert `json:"terrainAlert,omitempty"`
	// LastSaid is the last transmission this position made to the aircraft,
	// and what kind it was, for a pilot who asks for it again.
	LastSaid         string                        `json:"lastSaid,omitempty"`
	LastSaidIn       map[contract.Language]string  `json:"lastSaidIn,omitempty"`
	LastSaidCategory contract.TransmissionCategory `json:"lastSaidCategory,omitempty"`
	// ArrivalClearance is the arrival as it was said, and whether it came back.
	ArrivalClearance *Instruction `json:"arrivalClearance,omitempty"`
	// Direct is the fix this position last cleared the aircraft direct to,
	// and DirectClearance the transmission that did, for its readback.
	Direct          string       `json:"direct,omitempty"`
	DirectClearance *Instruction `json:"directClearance,omitempty"`
	// Reminding is the last reminder about each instruction still to be read back,
	// until word of it comes (reminder.go).
	Reminding []Reminder `json:"reminding,omitempty"`
	// RouteBefore is the route as it was before the last arrival or direct
	// cleared, until that has played (route_unheard.go).
	RouteBefore *routeBefore `json:"routeBefore,omitempty"`
	// LastIssued is the ID of the newest instruction that needs a readback, so
	// a readback is checked against what was said last.
	LastIssued string `json:"lastIssued,omitempty"`

	HandedTo string `json:"handedTo,omitempty"`
	// HandedFrom is the station that did the handing. Controller state is
	// private to a role and a flight, not to a position, so every centre a
	// flight crosses shares it. HandedTo alone would read to the receiving
	// centre as its own handoff, and it would never hand the aircraft on.
	HandedFrom string `json:"handedFrom,omitempty"`
	// Handoff is the contact instruction HandedFrom gave.
	Handoff string `json:"handoff,omitempty"`
	// HandoffHz is the channel Handoff named.
	HandoffHz contract.FrequencyHz `json:"handoffHz,omitempty"`
	// HandoffSaid is Handoff in every other language.
	HandoffSaid map[contract.Language]string `json:"handoffSaid,omitempty"`
	// HandedFrequencyHz is the channel the handoff named, HandedAt when it was
	// last heard, or decided while nobody knows, and HandoffRepeats how often it
	// has been said again to a pilot who did not change.
	HandedFrequencyHz contract.FrequencyHz `json:"handedFrequencyHz,omitempty"`
	HandedAt          time.Time            `json:"handedAt"`
	HandoffRepeats    int                  `json:"handoffRepeats,omitempty"`
	// HandedID is that call while nobody knows yet whether the pilot heard it.
	HandedID string `json:"handedId,omitempty"`
	// HandoffReceivedAt is when another centre's handoff of this aircraft
	// arrived here, and NoContactCalls and NoContactAt how often and when this
	// position has since told that centre the pilot never called.
	HandoffReceivedAt time.Time `json:"handoffReceivedAt,omitzero"`
	NoContactCalls    int       `json:"noContactCalls,omitempty"`
	NoContactAt       time.Time `json:"noContactAt,omitzero"`
	// Offers is this position's side of the handoff protocol: an offer
	// outstanding, one accepted and not yet acted on, the last refusal.
	Offers contract.HandoffOffers `json:"offers"`
	// Arrival is the published procedure this position cleared the aircraft
	// for, so it is not cleared for it twice.
	Arrival string `json:"arrival,omitempty"`
	// ArrivalTransition and ArrivalVia are how an arrival the aircraft did not
	// file is joined: the enroute transition, and the fix it was cleared direct
	// to. Empty for an arrival on the route, whose route says both.
	ArrivalTransition string `json:"arrivalTransition,omitempty"`
	ArrivalVia        string `json:"arrivalVia,omitempty"`
	// DescendVia is the arrival cleared with its published altitudes, which is
	// a descent clearance as well as a route: nothing further is assigned.
	DescendVia bool `json:"descendVia,omitempty"`
	// DescendViaFt is the lowest altitude the arrival publishes, which is where
	// a descend-via clearance takes the aircraft.
	DescendViaFt int `json:"descendViaFt,omitempty"`
	// DescendViaLanding is the runway transition the descend-via clearance
	// named, so a repeat of it says the same thing.
	DescendViaLanding string `json:"descendViaLanding,omitempty"`
	// ArrivalRunway is the destination's landing runway the arrival was cleared
	// for. When the field changes to another, the arrival is amended to one
	// serving it. Empty for an arrival recorded without one, which is left as
	// it is.
	ArrivalRunway string `json:"arrivalRunway,omitempty"`
	// ViaSuspended is a descend-via clearance an assigned altitude interrupted.
	// The altitude cancels the arrival's published ones until "descend via" is
	// said again (FAA JO 7110.65 4-5-7, AIM 5-4-1).
	ViaSuspended bool `json:"viaSuspended,omitempty"`
	// EstablishedFt is the level the aircraft was last seen at, within the
	// Mode C tolerance, and QueriedFt the level it was asked to verify after
	// leaving it. Both are levels rather than flags, so a new level is a new
	// question.
	EstablishedFt int `json:"establishedFt,omitempty"`
	QueriedFt     int `json:"queriedFt,omitempty"`
	// QueriedShowingFt is where the aircraft was when asked, QueriedAtTurn how
	// many transmissions the pilot had made by then, and DescentQueriedFt the
	// level it was asked its intentions after falling from without answering.
	QueriedShowingFt int    `json:"queriedShowingFt,omitempty"`
	QueriedAtTurn    uint64 `json:"queriedAtTurn,omitempty"`
	DescentQueriedFt int    `json:"descentQueriedFt,omitempty"`
	AltimeterQueried bool   `json:"altimeterQueried,omitempty"`
	// ViaCancelled is a descend-via clearance a deviation around weather took
	// the aircraft off. Unlike a suspension it is not given back when traffic
	// clears: the pilot says when the weather is behind them, by asking to
	// rejoin the arrival at a fix on it.
	ViaCancelled bool `json:"viaCancelled,omitempty"`
	// Deviating is an aircraft off its route around weather with nothing since
	// to say it is back: a direct, an arrival, or the pilot reporting on course.
	Deviating     bool     `json:"deviating,omitempty"`
	TrafficCalled uint8    `json:"trafficCalled,omitempty"`
	CalledTracks  []string `json:"calledTracks,omitempty"`

	LastCoordination    string `json:"lastCoordination,omitempty"`
	LastDeliveryFailure string `json:"lastDeliveryFailure,omitempty"`
}

func (s *State) Called(trackID string) bool {
	return slices.Contains(s.CalledTracks, trackID)
}

// handedOnBy reports whether this position is the one that already handed the
// aircraft on.
//
// It goes by station and not by role: every centre a flight crosses shares one
// state, so HandedTo may record another centre's handoff.
func (s *State) handedOnBy(stationID string) bool {
	if s.HandedTo == "" {
		return false
	}
	if s.HandedFrom == "" {
		// Written by an older console, which recorded no station. Taking it as
		// this position's keeps an aircraft from being handed on twice, at the
		// cost of a handoff that may still be owed.
		return true
	}
	return s.HandedFrom == stationID
}

func initialState() State { return State{SchemaVersion: stateSchema} }

func encodeState(state State) json.RawMessage {
	return contract.EncodeState(contract.RoleCenter, state)
}

func decodeState(raw json.RawMessage) (State, error) {
	return contract.DecodeState(contract.RoleCenter, raw, stateSchema, func(s *State) uint16 { return s.SchemaVersion })
}

type pilotTurnObserved = contract.TurnObserved
type radarContact struct {
	AltitudeFt int `json:"altitudeFt,omitempty"`
	// FromFt is where the aircraft was when it reported AltitudeFt.
	FromFt int `json:"fromFt,omitempty"`
	// Station is the position that identified the aircraft.
	Station string `json:"station,omitempty"`
	// ID is the call that says so to the pilot, where one does.
	ID string `json:"id,omitempty"`
}
type altitudeIssued struct {
	Assignment Assignment `json:"assignment"`
	// HoldsArrival is a level given in place of a descend via that was due
	// and not separated: the arrival waits for descendVia, as it does behind
	// any other assigned altitude.
	HoldsArrival bool `json:"holdsArrival,omitempty"`
}
type altitudeRefused struct {
	AltitudeFt int    `json:"altitudeFt"`
	Reason     string `json:"reason"`
	// Owed is set when the refusal is traffic: the level is still wanted and
	// this position will give it when it can.
	Owed bool `json:"owed,omitempty"`
}

// alertEnded is an encounter over: the aircraft may be alerted about that one
// again if it converges again.
type alertEnded struct {
	TrackID string `json:"trackId"`
}

// levelOwed is a level a safety alert's resolution replaced, given back when
// the traffic is clear.
type levelOwed struct {
	AltitudeFt int `json:"altitudeFt"`
	// OverGround is the rest of a descent high ground stopped.
	OverGround bool `json:"overGround,omitempty"`
}

// safetyAlert is a predicted loss of separation this position told the pilot
// about (FAA JO 7110.65 2-1-6).
type safetyAlert struct {
	TrackID    string  `json:"trackId"`
	InSeconds  int     `json:"inSeconds"`
	DistanceNM float64 `json:"distanceNm"`
	// Planned is a loss kept from happening with an ordinary instruction,
	// rather than a safety alert.
	Planned bool      `json:"planned,omitempty"`
	At      time.Time `json:"at,omitzero"`
}
type transmissionConfirmed struct {
	ID       string `json:"id"`
	ReadBack bool   `json:"readBack,omitempty"`
}
type altitudeWithdrawn struct {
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

// transmitted is one thing this position said, kept so it can be said again.
type transmitted struct {
	contract.Phrase
	Category contract.TransmissionCategory `json:"category,omitempty"`
}

// levelHanded is the level Departure said the aircraft was going to.
type levelHanded struct {
	AltitudeFt int `json:"altitudeFt"`
	// FromFt is where the aircraft was when it was said.
	FromFt int `json:"fromFt,omitempty"`
}

// handoffReceived is what another centre told this one when it handed the
// aircraft over.
type handoffReceived struct {
	From              string `json:"from,omitempty"`
	AltitudeFt        int    `json:"altitudeFt,omitempty"`
	Lowered           bool   `json:"lowered,omitempty"`
	Arrival           string `json:"arrival,omitempty"`
	ArrivalTransition string `json:"arrivalTransition,omitempty"`
	ArrivalVia        string `json:"arrivalVia,omitempty"`
	DescendVia        bool   `json:"descendVia,omitempty"`
	DescendViaFt      int    `json:"descendViaFt,omitempty"`
	DescendViaLanding string `json:"descendViaLanding,omitempty"`
	Direct            string `json:"direct,omitempty"`
	// At is when the handoff arrived, which noContactAfter is measured from.
	At time.Time `json:"at,omitzero"`
}

// noContactCalled is this position telling the centre that sent it an aircraft
// that the pilot has not called.
type noContactCalled struct {
	At time.Time `json:"at"`
}

type arrivalCleared struct {
	Procedure       string `json:"procedure"`
	DestinationICAO string `json:"destinationIcao,omitempty"`
	// Transition and Via are how an arrival the aircraft did not file is
	// joined: "cleared direct DABUK, DABU one A arrival".
	Transition string `json:"transition,omitempty"`
	Via        string `json:"via,omitempty"`
	// ID and Text are the transmission that cleared it, so its readback is
	// checked against what was said rather than against a level.
	ID string `json:"id,omitempty"`
	contract.Phrase
	// At is when it was said.
	At time.Time `json:"at"`
	// DescendVia is "descend via" rather than "cleared via", and BottomFt the
	// lowest altitude the arrival publishes on the path that planned it.
	DescendVia bool `json:"descendVia,omitempty"`
	BottomFt   int  `json:"bottomFt,omitempty"`
	// Landing is the runway transition said with it: "landing west".
	Landing string `json:"landing,omitempty"`
	// Runway is the destination's landing runway for this aircraft when it was
	// cleared, which a runway change is measured against.
	Runway string `json:"runway,omitempty"`
	// Resumes is a descend-via said again after an assigned altitude
	// suspended it: the arrival's altitudes replace that one.
	Resumes bool `json:"resumes,omitempty"`
	// Supersedes is a descend-via given while a level stood: the arrival's
	// altitudes replace it.
	Supersedes bool `json:"supersedes,omitempty"`
	// Elements is what it told the aircraft to do.
	Elements []contract.Element `json:"elements,omitempty"`
}

// deviationApproved is a deviation around weather this position approved
// (FAA JO 7110.65 2-6-4), and the fix the aircraft rejoins at, or, off an
// arrival, the altitude it maintains instead of the arrival's.
type deviationApproved struct {
	// ID is the call that also clears the aircraft direct, so that both are taken
	// back together.
	ID         string `json:"id,omitempty"`
	Direction  string `json:"direction,omitempty"`
	Fix        string `json:"fix,omitempty"`
	AltitudeFt int    `json:"altitudeFt,omitempty"`
	CancelsVia bool   `json:"cancelsVia,omitempty"`
}

// deviationRefused is one this position could not approve, and why.
type deviationRefused struct {
	Direction string `json:"direction,omitempty"`
	TrackID   string `json:"trackId,omitempty"`
	// Reason is "terrain" where it was the ground and not an aircraft.
	Reason string `json:"reason,omitempty"`
}

// directCleared is the aircraft cleared direct to a fix on its route.
type directCleared struct {
	Fix string `json:"fix"`
	ID  string `json:"id"`
	contract.Phrase
	// Rejoins is a direct back onto an arrival whose altitudes wait until the
	// aircraft is past high ground on the way to it.
	Rejoins bool `json:"rejoins,omitempty"`
	// At is when it was said, and Elements what it told the aircraft to do.
	At       time.Time          `json:"at,omitzero"`
	Elements []contract.Element `json:"elements,omitempty"`
}

// directRefused is a direct asked for and not given.
type directRefused struct {
	Fix string `json:"fix"`
	// Reason is "terrain" where the ground on the way does not allow it.
	Reason string `json:"reason,omitempty"`
}

type handedOff struct {
	To      contract.Role `json:"to"`
	Station string        `json:"station,omitempty"`
	// From is the position that handed the aircraft on, because the next one
	// along shares this state and must not read somebody else's handoff as
	// its own.
	From        string               `json:"from,omitempty"`
	FrequencyHz contract.FrequencyHz `json:"frequencyHz,omitempty"`
	// Words are the instruction as it was said, so a pilot who asks for the
	// frequency change after it was given hears the same one again.
	Words string                       `json:"words,omitempty"`
	Said  map[contract.Language]string `json:"said,omitempty"`
	// At is when it was decided. The minute a pilot has to change runs from
	// hearing it (handoffSettled).
	At time.Time `json:"at"`
	// ID is the transmission that said it, empty where nothing was said.
	ID string `json:"id,omitempty"`
}

// handoffRepeated is the handoff said again to a pilot who stayed on this
// frequency.
type handoffRepeated struct {
	At time.Time `json:"at"`
	ID string    `json:"id,omitempty"`
}

// handoffSettled is word of whether the pilot heard the handoff.
type handoffSettled struct {
	At        time.Time `json:"at"`
	Delivered bool      `json:"delivered,omitempty"`
}

// handoffWithdrawn is a handoff to another centre this position no longer
// stands by: the aircraft is calling it from inside its own sky, with no other
// centre's boundary ahead.
type handoffWithdrawn struct {
	At time.Time `json:"at"`
}

// withdrawHandoff forgets a handoff this position made, so it works the
// aircraft again.
func (s *State) withdrawHandoff() {
	s.HandedTo, s.HandedFrom, s.Handoff, s.HandoffSaid, s.HandoffHz = "", "", "", nil, 0
	s.HandedFrequencyHz, s.HandedAt, s.HandoffRepeats, s.HandedID = 0, time.Time{}, 0, ""
	s.Offers.Transferred()
}

type coordinationSeen struct {
	Kind string `json:"kind"`
}
type deliveryRecorded = contract.DeliveryRecorded

// flightSessionEnded carries nothing: everything about the session is
// forgotten.
type flightSessionEnded struct{}

func (s *State) apply(event contract.DomainEvent) error {
	if handled, err := questions.Apply(&s.Asking, event); handled {
		return err
	}
	switch event.Kind {
	case eventClearanceWorked:
		payload, err := contract.DecodeEvent[clearanceWorked](contract.RoleCenter, event)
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
		if _, err := contract.DecodeEvent[flightSessionEnded](contract.RoleCenter, event); err != nil {
			return err
		}
		// A new session in the same airframe is a different journey, so the
		// whole state is reset rather than chosen fields.
		*s = State{SchemaVersion: s.SchemaVersion}

	case eventPilotTurnObserved:
		payload, err := contract.DecodeEvent[pilotTurnObserved](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.PilotTurns++
		s.LastIntent = payload.Intent
		s.AlsoHeard = payload.Also

	case eventRadarContact:
		payload, err := contract.DecodeEvent[radarContact](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if payload.Station != s.IdentifiedBy {
			// A new controller. The traffic calls the last centre made do not
			// count against this one's limit.
			s.TrafficCalled, s.CalledTracks = 0, nil
		}
		s.Identified = true
		s.IdentifiedBy = payload.Station
		if payload.ID != "" {
			s.Contact = &contactSaid{ID: payload.ID, Station: payload.Station}
		}
		if payload.AltitudeFt > 0 {
			s.ReportedAltitudeFt, s.ReportedFromFt = payload.AltitudeFt, payload.FromFt
		}

	case eventRouteAsked:
		payload, err := contract.DecodeEvent[routeAsked](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.RouteAsked = &payload

	case eventAnswerSettled:
		payload, err := contract.DecodeEvent[answerSettled](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.answerSettled(payload)

	case eventAltitudeIssued:
		payload, err := contract.DecodeEvent[altitudeIssued](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		assignment := payload.Assignment
		s.Assigned = &assignment
		if s.DescendVia || payload.HoldsArrival {
			s.DescendVia, s.ViaSuspended = false, true
		}
		if s.WantedFt != 0 && (assignment.AltitudeFt == s.WantedFt ||
			(s.WantedOverGround && assignment.AltitudeFt < s.WantedFt)) {
			// All of it, or past the ground it was waiting for and lower still.
			s.WantedFt, s.WantedOverGround = 0, false
		}
		s.LastIssued = assignment.ID

	case eventAltitudeRefused:
		payload, err := contract.DecodeEvent[altitudeRefused](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if payload.Owed {
			s.WantedFt, s.WantedOverGround = payload.AltitudeFt, payload.Reason == string(heldByTerrain)
		}

	case eventSafetyAlert:
		payload, err := contract.DecodeEvent[safetyAlert](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.AlertedAt = payload.At
		if !slices.Contains(s.AlertedTracks, payload.TrackID) {
			s.AlertedTracks = append(s.AlertedTracks, payload.TrackID)
		}
		if !payload.Planned {
			s.UrgentTracks = append(s.UrgentTracks, payload.TrackID)
		}
		// An alert names the traffic, so the traffic has been called. When the
		// encounter ends the alert is forgotten and this is not, or the same
		// aircraft would be called as new traffic.
		if !s.Called(payload.TrackID) {
			s.CalledTracks = append(s.CalledTracks, payload.TrackID)
		}

	case eventLevelReached:
		payload, err := contract.DecodeEvent[levelReached](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.EstablishedFt = payload.AltitudeFt

	case eventAltitudeQueried:
		payload, err := contract.DecodeEvent[altitudeQueried](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.QueriedFt, s.QueriedShowingFt, s.QueriedAtTurn = payload.AssignedFt, payload.ObservedFt, payload.Turns

	case eventAltimeterQueried:
		if _, err := contract.DecodeEvent[altimeterQueried](contract.RoleCenter, event); err != nil {
			return err
		}
		s.AltimeterQueried = true

	case eventAlertEnded:
		payload, err := contract.DecodeEvent[alertEnded](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		over := func(trackID string) bool { return trackID == payload.TrackID }
		s.AlertedTracks = slices.DeleteFunc(s.AlertedTracks, over)
		s.UrgentTracks = slices.DeleteFunc(s.UrgentTracks, over)

	case eventLevelOwed:
		payload, err := contract.DecodeEvent[levelOwed](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.WantedFt, s.WantedOverGround = payload.AltitudeFt, payload.OverGround

	case eventTransmissionConfirmed:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if s.RouteBefore != nil && s.RouteBefore.ID == payload.ID {
			s.RouteBefore = nil
		}
		s.markerDone(payload.ID)
		if s.Assigned != nil && s.Assigned.ID == payload.ID {
			s.Assigned.Heard = true
			s.Assigned.Reminders = 0
			if payload.ReadBack {
				s.Assigned.ReadBack = true
			}
		}
		if s.ArrivalClearance != nil && s.ArrivalClearance.ID == payload.ID {
			s.ArrivalClearance.Heard, s.ArrivalClearance.Reminders = true, 0
			if payload.ReadBack {
				s.ArrivalClearance.ReadBack = true
			}
		}
		if s.DirectClearance != nil && s.DirectClearance.ID == payload.ID {
			s.DirectClearance.Heard, s.DirectClearance.Reminders = true, 0
			if payload.ReadBack {
				s.DirectClearance.ReadBack = true
			}
		}

	case eventAltitudeWithdrawn:
		payload, err := contract.DecodeEvent[altitudeWithdrawn](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if s.Assigned != nil && s.Assigned.ID == payload.ID {
			s.Assigned = nil
		}

	case eventRouteWithdrawn:
		payload, err := contract.DecodeEvent[altitudeWithdrawn](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.withdrawRoute(payload.ID)

	case eventReadbackRejected:
		if _, err := contract.DecodeEvent[readbackRejected](contract.RoleCenter, event); err != nil {
			return err
		}

	case eventReadbackOverdue:
		payload, err := contract.DecodeEvent[readbackOverdue](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.countReminder(payload.ID, 1)

	case eventReminderDecided:
		payload, err := contract.DecodeEvent[Reminder](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.reminding(payload)

	case eventReminderSettled:
		payload, err := contract.DecodeEvent[reminderSettled](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.reminderSettled(payload)

	case eventTrafficCalled:
		payload, err := contract.DecodeEvent[trafficCalled](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.TrafficCalled++
		if !s.Called(payload.TrackID) {
			s.CalledTracks = append(s.CalledTracks, payload.TrackID)
		}

	case eventArrivalCleared:
		payload, err := contract.DecodeEvent[arrivalCleared](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.keepRoute(payload.ID)
		if payload.Procedure != s.Arrival || payload.Via != "" {
			s.ArrivalTransition, s.ArrivalVia = payload.Transition, payload.Via
		}
		s.Arrival = payload.Procedure
		if payload.Runway != "" {
			s.ArrivalRunway = payload.Runway
		}
		s.DescendVia = s.DescendVia || payload.DescendVia
		if payload.DescendVia {
			s.DescendViaFt = payload.BottomFt
			s.DescendViaLanding = payload.Landing
			s.ViaSuspended, s.ViaCancelled = false, false
			if s.WantedOverGround {
				// The arrival is the rest of the descent.
				s.WantedFt, s.WantedOverGround = 0, false
			}
		}
		s.Deviating = false
		if payload.Resumes || payload.Supersedes {
			s.Assigned = nil
		}
		if payload.ID != "" {
			s.ArrivalClearance = &Instruction{ID: payload.ID, Phrase: payload.Phrase, At: payload.At, Elements: payload.Elements}
			s.LastIssued = payload.ID
		}

	case eventVectorTaken:
		payload, err := contract.DecodeEvent[OnVector](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.OnVector = &payload

	case eventVectorEnded:
		s.OnVector = nil

	case eventDirectCleared:
		payload, err := contract.DecodeEvent[directCleared](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.keepRoute(payload.ID)
		s.routeAnswered(payload.ID)
		// Direct to a fix is the end of any vector.
		s.OnVector = nil
		s.Deviating = false
		if payload.Rejoins {
			s.ViaCancelled, s.ViaSuspended = false, true
		}
		s.Direct = payload.Fix
		s.DirectClearance = &Instruction{ID: payload.ID, Phrase: payload.Phrase, At: payload.At, Elements: payload.Elements}
		s.LastIssued = payload.ID

	case eventDeviationApproved:
		payload, err := contract.DecodeEvent[deviationApproved](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if payload.ID != "" {
			s.keepRoute(payload.ID)
		}
		if payload.CancelsVia {
			s.DescendVia, s.ViaSuspended, s.ViaCancelled = false, false, true
		}
		s.Deviating = true

	case eventDeviationEnded:
		s.Deviating = false

	case eventTerrainAlert:
		payload, err := contract.DecodeEvent[terrainAlerted](contract.RoleCenter, event)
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

	case eventDeviationRefused:
		if _, err := contract.DecodeEvent[deviationRefused](contract.RoleCenter, event); err != nil {
			return err
		}

	case eventDirectRefused:
		if _, err := contract.DecodeEvent[directRefused](contract.RoleCenter, event); err != nil {
			return err
		}

	case eventHandedOff:
		payload, err := contract.DecodeEvent[handedOff](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.HandedTo = string(payload.To)
		s.HandedFrom = payload.From
		s.Handoff, s.HandoffSaid, s.HandoffHz = payload.Words, payload.Said, payload.FrequencyHz
		s.HandedFrequencyHz = payload.FrequencyHz
		s.HandedAt, s.HandedID = payload.At, payload.ID
		s.HandoffRepeats = 0
		s.Offers.Transferred()

	case eventHandoffOffered:
		payload, err := contract.DecodeEvent[contract.PendingOffer](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.Offers.Offered(payload)

	case eventHandoffAnswered:
		payload, err := contract.DecodeEvent[contract.HandoffAnswered](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.Offers.Answered(payload)

	case eventHandoffRepeated:
		payload, err := contract.DecodeEvent[handoffRepeated](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.HandedAt, s.HandedID = payload.At, payload.ID
		s.HandoffRepeats++

	case eventHandoffSettled:
		payload, err := contract.DecodeEvent[handoffSettled](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.HandedAt, s.HandedID = payload.At, ""
		if !payload.Delivered {
			// Said again on the next report.
			s.HandedAt = payload.At.Add(-handoffRepeatAfter)
		}

	case eventNoContactCalled:
		payload, err := contract.DecodeEvent[noContactCalled](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.NoContactCalls++
		s.NoContactAt = payload.At

	case eventHandoffWithdrawn:
		if _, err := contract.DecodeEvent[handoffWithdrawn](contract.RoleCenter, event); err != nil {
			return err
		}
		s.withdrawHandoff()

	case eventLevelHanded:
		payload, err := contract.DecodeEvent[levelHanded](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.ReportedAltitudeFt, s.ReportedFromFt = payload.AltitudeFt, payload.FromFt

	case eventHandoffReceived:
		payload, err := contract.DecodeEvent[handoffReceived](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if payload.From != "" {
			s.HandedFrom = payload.From
		}
		if !payload.At.IsZero() {
			s.HandoffReceivedAt, s.NoContactCalls, s.NoContactAt = payload.At, 0, time.Time{}
		}
		if payload.AltitudeFt > 0 && (s.Assigned == nil || s.Assigned.AltitudeFt != payload.AltitudeFt) {
			// Given and read back to the last centre: a level the pilot has,
			// not one this position is waiting to hear back.
			s.Assigned = &Assignment{ID: handedID, AltitudeFt: payload.AltitudeFt, Heard: true, ReadBack: true,
				Lowered: payload.Lowered}
		}
		if payload.Arrival != "" {
			s.Arrival = payload.Arrival
			s.ArrivalTransition, s.ArrivalVia = payload.ArrivalTransition, payload.ArrivalVia
			if s.ArrivalClearance == nil {
				s.ArrivalClearance = &Instruction{ID: "handoff", Heard: true, ReadBack: true}
			}
		}
		if payload.DescendVia {
			s.DescendVia = true
			s.DescendViaFt, s.DescendViaLanding = payload.DescendViaFt, payload.DescendViaLanding
			s.ViaSuspended, s.ViaCancelled = false, false
			s.Assigned = nil
		}
		if payload.Direct != "" {
			s.Direct = payload.Direct
			if s.DirectClearance == nil {
				s.DirectClearance = &Instruction{ID: "handoff", Heard: true, ReadBack: true}
			}
		}

	case eventCoordinationSeen:
		payload, err := contract.DecodeEvent[coordinationSeen](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.LastCoordination = payload.Kind

	case eventTransmitted:
		payload, err := contract.DecodeEvent[transmitted](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.LastSaid, s.LastSaidIn = payload.Text, payload.Said
		s.LastSaidCategory = payload.Category

	case eventDeliveryRecorded:
		payload, err := contract.DecodeEvent[deliveryRecorded](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		if payload.Delivered {
			s.LastDeliveryFailure = ""
		} else {
			s.LastDeliveryFailure = payload.Reason
		}

	case eventDescentQueried:
		payload, err := contract.DecodeEvent[descentQueried](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		s.DescentQueriedFt = payload.AssignedFt
	case eventEmergencyDeclared:
		payload, err := contract.DecodeEvent[emergencyDeclared](contract.RoleCenter, event)
		if err != nil {
			return err
		}
		emergency := payload.Emergency
		s.Emergency = &emergency

	default:
		return fmt.Errorf("center: cannot reduce foreign or unknown event %q", event.Kind)
	}
	return nil
}

// clearanceWorked is the clearance this record is about.
type clearanceWorked = contract.ClearanceWorked
