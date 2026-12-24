package contract

import (
	"fmt"
	"slices"
	"time"
)

// InputKind is one of the mechanisms by which a self-contained controller is
// activated. The role package owns what each input means and how it reacts.
type InputKind string

const (
	InputPilotTranscript InputKind = "pilot_transcript"
	InputWorldChanged    InputKind = "world_changed"
	InputTimerFired      InputKind = "timer_fired"
	InputCoordination    InputKind = "coordination"
	InputDeliveryResult  InputKind = "delivery_result"
	// InputAircraftReading is the aircraft answering a query a controller
	// made (Outcome.Queries): the datarefs it read and their values.
	InputAircraftReading InputKind = "aircraft_reading"
	// InputMenuWanted asks a role for the calls it would take by button. The
	// runtime answers it from the role's Menu without running policy, so it
	// commits nothing and no role declares it.
	InputMenuWanted InputKind = "menu_wanted"
)

// InputKinds is the complete runtime input family.
var InputKinds = []InputKind{
	InputPilotTranscript,
	InputWorldChanged,
	InputTimerFired,
	InputCoordination,
	InputDeliveryResult,
	InputAircraftReading,
	InputMenuWanted,
}

func (k InputKind) valid() bool {
	return slices.Contains(InputKinds, k)
}

// WorldView is an immutable snapshot. Controllers may reason from it but may
// not mutate shared world or station state directly.
//
// ObservedAt timestamps the snapshot, not the returns inside it; each Track
// carries its own observation time.
type WorldView struct {
	ObservedAt time.Time     `json:"observed_at"`
	Ownship    AircraftState `json:"ownship"`
	Tracks     []Track       `json:"tracks,omitempty"`
}

type WorldEvent struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
	// Announce, on a runway change, marks the one aircraft per position
	// through which that position tells everybody on its frequency (#1237).
	// Every aircraft tuned there hears what is said to it, so saying it once,
	// to one, is saying it to all; a position told about every aircraft it
	// works would otherwise say it once each.
	Announce bool `json:"announce,omitempty"`
}

// World event kinds every role may be told about. Most of what reaches a
// controller this way is an aircraft moving and is named by whoever publishes
// it; these are named here because more than one package has to agree on the
// word.
const (
	// WorldPositionReport is the ordinary one: this aircraft has moved.
	WorldPositionReport = "position_report"
	// WorldSessionEnded is the pilot saying the flight they were on is over,
	// and that whatever a controller remembers about them is about a different
	// journey. A console identifies a flight by the plugin installation, so
	// flying again tomorrow otherwise looks like the same aeroplane still
	// parked where it was.
	//
	// A role is free to ignore it. What it must not do is treat it as an
	// aircraft that moved.
	WorldSessionEnded = "session_ended"
	// WorldRunwayChanged is the field the aircraft is at turning its runways
	// round, recorded once for every position there (#1230). It carries the
	// world as an ordinary report does, so a role rechecks the runway it gave
	// the aircraft at once rather than at its next report; Detail is the
	// change, "CYOW 25 to 07", for a log.
	WorldRunwayChanged = "runway_changed"
)

type TimerEvent struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// ArmedAtTurn is the turn count when this timer was set, carried back so a
	// deadline can be compared against what the aircraft has said since.
	ArmedAtTurn uint64 `json:"armed_at_turn,omitempty"`
}

type CoordinationEvent struct {
	Kind    string `json:"kind"`
	From    Role   `json:"from"`
	To      Role   `json:"to"`
	Payload []byte `json:"payload,omitempty"`
	// FromStation is the position that sent it, stamped by the carrier from
	// the committed outcome, so an answer can be addressed to that position
	// rather than to whoever works the role.
	FromStation string `json:"from_station,omitempty"`
	// Offer is the handoff offer this coordination makes or answers.
	Offer string `json:"offer,omitempty"`
}

type DeliveryResult struct {
	TransmissionID string `json:"transmission_id"`
	Delivered      bool   `json:"delivered"`
	Reason         string `json:"reason,omitempty"`
}

// Input is the complete fact set presented to a controller for one activation.
// Exactly one kind-specific pointer must be populated.
type Input struct {
	EventID    string    `json:"event_id"`
	Kind       InputKind `json:"kind"`
	OccurredAt time.Time `json:"occurred_at"`
	// ReceivedAt is when this input reached the controller, which is not when
	// it happened. A pilot's turn is stamped when they spoke; transcription,
	// ordering behind an earlier turn and the model's own latency all sit
	// between that and the moment a controller decides anything, and on a busy
	// console that gap has been observed at forty seconds.
	//
	// It is set by the runtime rather than by whoever published the input, so
	// it means "when the decision was taken" rather than "when the work was
	// queued". Deadlines this controller sets are measured from it; see Since.
	ReceivedAt time.Time   `json:"received_at"`
	Flight     FlightView  `json:"flight"`
	Station    StationView `json:"station"`
	World      WorldView   `json:"world"`

	Transcript   *Transcript        `json:"transcript,omitempty"`
	WorldEvent   *WorldEvent        `json:"world_event,omitempty"`
	Timer        *TimerEvent        `json:"timer,omitempty"`
	Coordination *CoordinationEvent `json:"coordination,omitempty"`
	Delivery     *DeliveryResult    `json:"delivery,omitempty"`
	Reading      *AircraftReading   `json:"reading,omitempty"`
	MenuWanted   *MenuWanted        `json:"menu_wanted,omitempty"`
}

// AircraftReading is what the aircraft read for a controller's query. A
// dataref it could not read, or that is not a single number, is absent rather
// than reported, so Values may hold fewer than were asked for, or none.
type AircraftReading struct {
	// ID is the query's, so its answer can be told from a stale one.
	ID     string             `json:"id"`
	Values map[string]float64 `json:"values,omitempty"`
	At     time.Time          `json:"at"`
}

// OnFrequency reports whether the aircraft was positively known to be tuned to
// this station. It is an addressability gate, not a surveillance filter.
func (i *Input) OnFrequency() bool {
	return i.Flight.ActiveFrequencyHz != 0 &&
		i.Station.FrequencyHz != 0 &&
		i.Flight.ActiveFrequencyHz == i.Station.FrequencyHz
}

// Validate rejects ambiguous or incomplete runtime inputs before controller
// policy sees them.
func (i *Input) Validate() error {
	if i.EventID == "" {
		return fmt.Errorf("atc contract: input event id is required")
	}
	if !i.Kind.valid() {
		return fmt.Errorf("atc contract: unknown input kind %q", i.Kind)
	}
	if i.Flight.ID == "" {
		return fmt.Errorf("atc contract: flight id is required")
	}
	if err := i.Station.Role.Validate(); err != nil {
		return err
	}

	present := 0
	for _, set := range []bool{
		i.Transcript != nil,
		i.WorldEvent != nil,
		i.Timer != nil,
		i.Coordination != nil,
		i.Delivery != nil,
		i.Reading != nil,
		i.MenuWanted != nil,
	} {
		if set {
			present++
		}
	}
	if present != 1 {
		return fmt.Errorf("atc contract: input %s has %d payloads, want exactly one", i.EventID, present)
	}

	want := map[InputKind]bool{
		InputPilotTranscript: i.Transcript != nil,
		InputWorldChanged:    i.WorldEvent != nil,
		InputTimerFired:      i.Timer != nil,
		InputCoordination:    i.Coordination != nil,
		InputDeliveryResult:  i.Delivery != nil,
		InputAircraftReading: i.Reading != nil,
		InputMenuWanted:      i.MenuWanted != nil,
	}
	if !want[i.Kind] {
		return fmt.Errorf("atc contract: input %s payload does not match kind %s", i.EventID, i.Kind)
	}
	return nil
}

// PilotIsAnswering reports that the aircraft has transmitted since the turn
// this role last worked, so a transmission of theirs is somewhere between
// captured and understood.
//
// It is the question a deadline about the pilot has to ask before it fires. A
// role that has worked through turn four and is told the console has captured
// five is a role whose reminder would land on somebody mid-sentence, or on
// somebody who finished speaking while the model was still reading them.
//
// The comparison lives here because the vocabulary is shared and the decision
// is not: what a role does about a turn in flight — wait, re-arm, give up — is
// its own, and nothing here says.
func (i *Input) PilotIsAnswering(workedThrough uint64) bool {
	return i.Flight.TurnsCaptured > workedThrough
}

// Since is the moment a deadline this controller sets should be measured from.
//
// Never OccurredAt. A policy deadline opened at the time the pilot keyed up has
// already been running for however long the console took to answer them.
// Readback deadlines have a later boundary still: Delivery creates those from
// the successful delivery result, after synthesis and playback have finished.
//
// Falls back to OccurredAt for an input published by an older console, which
// restores the old behaviour rather than producing a zero deadline that fires
// immediately for every flight at once.
func (i *Input) Since() time.Time {
	if !i.ReceivedAt.IsZero() {
		return i.ReceivedAt
	}
	return i.OccurredAt
}

// OnHeading is the input as it will be once the aircraft is flying a true
// heading: what separation predicts a new vector from.
func (i *Input) OnHeading(trueHeading float64) Input {
	turned := *i
	turned.World.Ownship.HeadingDeg = trueHeading
	return turned
}
