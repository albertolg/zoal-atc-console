package contract

import (
	"encoding/json"
	"fmt"
)

// Recorder accumulates one activation's events and coordination, so a policy
// branch records a decision where it is made and the outcome is assembled
// once, at the end.
//
// It decides nothing. A role embeds it in a recorder of its own, and what that
// role says, which deadlines wait for the saying, and what its coordination
// carries stay methods on the role's type. The first failure is kept and every
// later call is a no-op, so a branch can record several things and check once.
type Recorder struct {
	Events       []DomainEvent
	Coordination []CoordinationEffect
	Queries      []AircraftQuery
	Err          error
}

// Add records one role-owned event.
func (r *Recorder) Add(kind string, payload any) {
	if r.Err != nil {
		return
	}
	event, err := Event(kind, payload)
	if err != nil {
		r.Err = err
		return
	}
	r.Events = append(r.Events, event)
}

// Tell addresses one coordination effect, encoding the payload the role built.
func (r *Recorder) Tell(effect CoordinationEffect, payload any) {
	if r.Err != nil {
		return
	}
	body, err := json.Marshal(payload)
	if err != nil {
		r.Err = err
		return
	}
	effect.Payload = body
	r.Coordination = append(r.Coordination, effect)
}

// Transmit is the outcome that says something.
func (r *Recorder) Transmit(transmission *Transmission, timers ...TimerChange) (Outcome, error) {
	if r.Err != nil {
		return Outcome{}, r.Err
	}
	return Outcome{
		Events: r.Events, Transmission: transmission,
		Timers: timers, Coordination: r.Coordination, Queries: r.Queries,
	}, nil
}

// Silent is the outcome that says nothing, and why.
func (r *Recorder) Silent(reason string, timers ...TimerChange) (Outcome, error) {
	if r.Err != nil {
		return Outcome{}, r.Err
	}
	return Outcome{
		Events: r.Events, Timers: timers,
		Coordination: r.Coordination, Queries: r.Queries, NoActionReason: reason,
	}, nil
}

// TransmissionID is stable for one input, so a reclaimed turn republishing its
// committed outcome names the same transmission rather than a second one.
func (i *Input) TransmissionID() string { return i.EventID + ":tx" }

// Say builds a role's transmission on the channel the input arrived on.
// Whether the category wants a readback is the role's to say.
func Say(role Role, input Input, category TransmissionCategory, text string, readback bool) *Transmission {
	return &Transmission{
		ID:               input.TransmissionID(),
		Role:             role,
		StationID:        input.Station.ID,
		FrequencyHz:      input.Station.FrequencyHz,
		Category:         category,
		Text:             text,
		RequiresReadback: readback,
	}
}

// SayIn is Say with words Messages built: Text in English, and Spoken in
// the pilot's language where that is another and the words differ.
func SayIn(role Role, input Input, category TransmissionCategory, words Words, readback bool) *Transmission {
	transmission := Say(role, input, category, words.In(LanguageEnglish), readback)
	Speaking(transmission, input.Flight.Language, words.In(input.Flight.Language))
	return transmission
}

// Speaking gives a transmission the words it is said in, in a language other
// than English. English, or words identical to Text, leave it as it was.
func Speaking(transmission *Transmission, language Language, spoken string) {
	if transmission == nil || language.English() || spoken == "" || spoken == transmission.Text {
		return
	}
	transmission.Spoken, transmission.Language = spoken, language.Or()
}

// DecodeEvent reads a role's own event payload back while reducing it.
func DecodeEvent[T any](role Role, event DomainEvent) (T, error) {
	var payload T
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return payload, fmt.Errorf("%s: reduce %s: %w", role, event.Kind, err)
	}
	return payload, nil
}

// RecorderMark is how much a recorder held at one moment.
type RecorderMark struct{ events, coordination int }

// Mark is the moment to go back to where what is about to be recorded may come
// to nothing.
func (r *Recorder) Mark() RecorderMark {
	return RecorderMark{events: len(r.Events), coordination: len(r.Coordination)}
}

// Rewind forgets the events and coordination recorded since a mark.
func (r *Recorder) Rewind(to RecorderMark) {
	r.Events, r.Coordination = r.Events[:to.events], r.Coordination[:to.coordination]
}
