package contract

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// DomainEvent is controller-owned state change data. Kind must be namespaced
// by role, for example ground.contact_established.
type DomainEvent struct {
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// Event marshals controller event data without exposing JSON mechanics at call
// sites.
func Event(kind string, payload any) (DomainEvent, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return DomainEvent{}, fmt.Errorf("atc contract: encode event %s: %w", kind, err)
	}
	return DomainEvent{Kind: kind, Payload: body}, nil
}

type TransmissionCategory string

const (
	CategoryAdvisory            TransmissionCategory = "advisory"
	CategoryInstruction         TransmissionCategory = "instruction"
	CategoryClearance           TransmissionCategory = "clearance"
	CategorySafetyAlert         TransmissionCategory = "safety_alert"
	CategoryEmergencyAssistance TransmissionCategory = "emergency_assistance"
	CategorySayAgain            TransmissionCategory = "say_again"
	// CategoryBroadcast is said to every aircraft on the frequency rather
	// than to one: "attention all aircraft, runway change". It names no
	// aircraft, so it may instruct nobody and want no readback; the runtime
	// refuses one that does.
	CategoryBroadcast TransmissionCategory = "broadcast"
)

// Transmission is a controller's complete, already-authorized radio effect.
// Shared runtime code delivers it but never chooses or rewrites its words.
type Transmission struct {
	ID               string               `json:"id"`
	Role             Role                 `json:"role"`
	StationID        string               `json:"station_id"`
	FrequencyHz      FrequencyHz          `json:"frequency_hz"`
	Category         TransmissionCategory `json:"category"`
	Text             string               `json:"text"`
	RequiresReadback bool                 `json:"requires_readback"`
	// Spoken is Text in the pilot's language, where they chose one other than
	// English and the role has words in it. It is what the cockpit says and
	// the chat window shows; Text stays English, because it is what the
	// readback check, the callsign check and every exchange handed to a model
	// read, and the pilot still reads back and types in English. Empty when
	// Text is what is said.
	Spoken string `json:"spoken,omitempty"`
	// Language is the language Spoken is in. Empty with Spoken.
	Language Language `json:"language,omitempty"`
	// Elements is what the words instructed, as data (uplink.go): for the
	// console's own pilots and the explorer, never sent to a socket. Empty
	// where the role has not written them, which a pilot flies as nothing
	// to do.
	Elements []Element `json:"elements,omitempty"`
	// Datalink is a transmission sent as text and elements rather than
	// spoken: the answer to a request made by datalink. It holds no airtime,
	// no other aircraft hears it, and the cockpit shows it.
	Datalink bool `json:"datalink,omitempty"`
	// StaleAt is when the words stop being true: traffic's clock position, a
	// vector turned from where the aircraft was. One still waiting for its
	// channel then is not said, and the role is told it was not
	// (DeliveryStale) so it can decide again from where the aircraft is now.
	// Zero is words that stay true, which is every answer to a pilot.
	StaleAt time.Time `json:"stale_at,omitzero"`
	// OwedSince is when the first of a run of these was decided, where the
	// ones before it went stale unsaid: the place in line is that one's, so an
	// aircraft on a busy channel is not sent to the back of it every time its
	// vector is worked out afresh.
	OwedSince time.Time `json:"owed_since,omitzero"`
	// Separates is an ordinary instruction, not a safety alert, that keeps the
	// aircraft apart from other traffic: a climb, descent, turn or stop for a
	// predicted loss of separation. It goes ahead of routine calls in its
	// station's line and still waits for the channel to be clear.
	Separates bool `json:"separates,omitempty"`
	// RunwayWaits is an instruction an empty runway is waiting for: "contact
	// Tower" to the aircraft at its line. To an aircraft the console flies it goes
	// ahead of the ordinary calls of the last minutes (transmission.runwayLead).
	RunwayWaits bool `json:"runway_waits,omitempty"`
}

// Separating marks what was decided as an instruction given to keep the
// aircraft apart from other traffic. A safety alert is left as it is: it waits
// for nothing.
func Separating(outcome Outcome) Outcome {
	if said := outcome.Transmission; said != nil && said.Category == CategoryInstruction {
		said.Separates = true
	}
	return outcome
}

// DeliveryStale is the DeliveryResult reason for a transmission never said
// because its words had stopped being true before its channel was free.
const DeliveryStale = "stale_before_the_channel_was_free"

// Stale reports words no longer true at a moment.
func (t *Transmission) Stale(at time.Time) bool {
	return !t.StaleAt.IsZero() && at.After(t.StaleAt)
}

// Said is what is said on the radio: Spoken where there is one, else Text.
func (t *Transmission) Said() string {
	if t.Spoken != "" {
		return t.Spoken
	}
	return t.Text
}

// SaidIn is the language Said is in, never empty.
func (t *Transmission) SaidIn() Language {
	if t.Spoken != "" {
		return t.Language.Or()
	}
	return LanguageEnglish
}

type TimerChange struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Cancel   bool      `json:"cancel"`
	Deadline time.Time `json:"deadline"`
	// ArmedAtTurn is how many turns the aircraft had transmitted when this
	// timer was set. The runtime stamps it; a role does not fill it in.
	//
	// It lets a deadline about the pilot tell, when it comes due, whether the
	// pilot is already answering, by comparing it with
	// FlightView.TurnsCaptured. Counts are compared rather than times, because
	// "they have spoken since I told them" stays true forever once they have.
	ArmedAtTurn uint64 `json:"armed_at_turn,omitempty"`
}

type CoordinationEffect struct {
	Kind    string `json:"kind"`
	From    Role   `json:"from"`
	To      Role   `json:"to"`
	Payload []byte `json:"payload,omitempty"`
	// StationID is the position a handoff told the pilot to contact, where it
	// named one. Several facilities can publish the same frequency, so the
	// frequency alone does not say whom the pilot will be calling.
	StationID string `json:"station_id,omitempty"`
	// Offer names the handoff offer this coordination makes or answers
	// (docs/architecture/handoffs.md). Empty for everything else.
	Offer string `json:"offer,omitempty"`
	// ChannelHz is the channel an offered handoff would send the pilot to, so
	// the offer reaches the position on it before anybody has said it.
	ChannelHz FrequencyHz `json:"channel_hz,omitempty"`
	// FlightID is the aircraft this coordination is about, where that is not
	// the one the outcome was decided for. Only a position telling its own role
	// may name one, because one position works several aircraft: a mayday on
	// final is a reason for a tower to speak to the departure lined up on that
	// runway. Activation drops one addressed to another role.
	FlightID string `json:"flight_id,omitempty"`
}

// Outcome is everything a controller decided during one activation. Runtime
// infrastructure commits Events before publishing any effects.
type Outcome struct {
	Events       []DomainEvent        `json:"events,omitempty"`
	Transmission *Transmission        `json:"transmission,omitempty"`
	Timers       []TimerChange        `json:"timers,omitempty"`
	Coordination []CoordinationEffect `json:"coordination,omitempty"`
	// Queries ask the aircraft to read datarefs, answered by an
	// InputAircraftReading. Reading only: nothing here can change the flight.
	Queries        []AircraftQuery `json:"queries,omitempty"`
	NoActionReason string          `json:"no_action_reason,omitempty"`
}

// Validate enforces structural controller authority at the runtime boundary.
func (o *Outcome) Validate(role Role) error {
	if err := role.Validate(); err != nil {
		return err
	}
	prefix := string(role) + "."
	for _, event := range o.Events {
		if !strings.HasPrefix(event.Kind, prefix) {
			return fmt.Errorf("atc contract: %s controller emitted foreign event %q", role, event.Kind)
		}
		if !json.Valid(event.Payload) {
			return fmt.Errorf("atc contract: event %s has invalid JSON payload", event.Kind)
		}
	}
	if o.Transmission != nil {
		if o.Transmission.Role != role {
			return fmt.Errorf("atc contract: %s controller emitted %s transmission", role, o.Transmission.Role)
		}
		if o.Transmission.ID == "" || strings.TrimSpace(o.Transmission.Text) == "" {
			return fmt.Errorf("atc contract: transmission id and text are required")
		}
		if o.NoActionReason != "" {
			return fmt.Errorf("atc contract: transmission and no-action reason are mutually exclusive")
		}
	}
	for _, query := range o.Queries {
		if strings.TrimSpace(query.ID) == "" || len(query.Datarefs) == 0 {
			return fmt.Errorf("atc contract: an aircraft query needs an id and a dataref")
		}
	}
	if o.Transmission == nil && len(o.Events) == 0 && len(o.Timers) == 0 && len(o.Coordination) == 0 &&
		len(o.Queries) == 0 && o.NoActionReason == "" {
		return fmt.Errorf("atc contract: empty outcome needs an explicit no-action reason")
	}
	return nil
}

// AircraftQuery asks the aircraft to read datarefs once. The ID is the role's,
// so the reading that answers it can be told from a stale one.
type AircraftQuery struct {
	ID       string   `json:"id"`
	Datarefs []string `json:"datarefs"`
}

// Announcing is outcome with words for every aircraft on the frequency said
// first. Where the outcome already says something to the aircraft, the
// announcement goes in front of it, in English and in the pilot's language, and
// the transmission keeps its category, its readback and the callsign it names.
// Where it says nothing, the announcement becomes the transmission, a
// broadcast. A transmission sent by datalink is heard by nobody else, so it is
// left unchanged and the announcement is not made.
func Announcing(outcome Outcome, role Role, input Input, words Words) Outcome {
	transmission := outcome.Transmission
	if transmission == nil {
		outcome.Transmission = SayIn(role, input, CategoryBroadcast, words, false)
		outcome.NoActionReason = ""
		return outcome
	}
	if transmission.Datalink {
		return outcome
	}
	said := *transmission
	said.Text = words.In(LanguageEnglish) + " " + transmission.Text
	if transmission.Spoken != "" {
		said.Spoken = words.In(transmission.Language) + " " + transmission.Spoken
	}
	outcome.Transmission = &said
	return outcome
}

// Preface puts a clause between the callsign and the rest of a transmission
// already built, in English and in the pilot's language (Prefaced). There may
// be no transmission to put it in.
func (t *Transmission) Preface(clause Words) {
	if t == nil {
		return
	}
	t.Text = Prefaced(Literal(t.Text), clause).In(LanguageEnglish)
	if t.Spoken != "" {
		t.Spoken = Prefaced(Literal(t.Spoken), clause).In(t.Language)
	}
}
