package contract

import (
	"context"
	"strings"
)

// A flight keeps one ID for its whole life on the console, so what a position
// remembers about it may be about another airport or another journey. These say
// when it is, as the event that starts the record again, already reduced onto the
// record by apply, the role's own reducer: what survives it is the role's.

// FacilityWorked is a record that is now about this field.
type FacilityWorked struct {
	Facility string `json:"facility"`
	Previous string `json:"previous,omitempty"`
}

// ClearanceWorked is a record that is now about the journey this clearance is
// for.
type ClearanceWorked struct {
	Clearance string `json:"clearance"`
	Previous  string `json:"previous,omitempty"`
	// Reset says everything remembered was about another journey.
	Reset bool `json:"reset,omitempty"`
}

// MovedAirport is the event, of the role's kind, for an aircraft on this
// position's frequency at another field than the one recorded, and nothing
// where the record is about this one. Only on the frequency: position reports
// are filed under whichever airport is nearest, and passing one is not working
// it.
func MovedAirport(kind, recorded string, input Input, apply func(DomainEvent) error) ([]DomainEvent, error) {
	facility := strings.TrimSpace(input.Station.Facility)
	if facility == "" || facility == recorded || !input.OnFrequency() {
		return nil, nil
	}
	return reduced(kind, FacilityWorked{Facility: facility, Previous: recorded}, apply)
}

// MovedJourney is the event, of the role's kind, for a flight whose strip holds
// another clearance than the one recorded, and nothing where it does not.
// worked says the position has worked the aircraft: a record that has, and
// names no clearance, is about a journey from before clearances were recorded,
// so it is not this one's either.
func MovedJourney(ctx context.Context, strips Strips, kind, recorded string, worked bool,
	input Input, apply func(DomainEvent) error) ([]DomainEvent, error) {
	cleared := StandingClearance(ctx, strips, input.Flight.ID)
	if cleared == "" || cleared == recorded {
		return nil, nil
	}
	return reduced(kind, ClearanceWorked{
		Clearance: cleared, Previous: recorded, Reset: recorded != "" || worked,
	}, apply)
}

// reduced is one event, once the role has reduced it onto its record.
func reduced(kind string, payload any, apply func(DomainEvent) error) ([]DomainEvent, error) {
	event, err := Event(kind, payload)
	if err != nil {
		return nil, err
	}
	if err := apply(event); err != nil {
		return nil, err
	}
	return []DomainEvent{event}, nil
}

// Following is this outcome with events that came before it recorded first.
func (o *Outcome) Following(events []DomainEvent) Outcome {
	out := *o
	if len(events) > 0 {
		out.Events = append(append([]DomainEvent{}, events...), o.Events...)
	}
	return out
}
