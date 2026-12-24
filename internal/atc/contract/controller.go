package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// Definition is discoverable controller metadata. It does not assemble the
// controller pipeline: the role package owns that behind Module.Handle.
type Definition struct {
	Role          Role
	Name          string
	StateSchema   uint16
	Subscriptions []InputKind
}

func (d *Definition) Validate() error {
	if err := d.Role.Validate(); err != nil {
		return err
	}
	if d.Name == "" {
		return fmt.Errorf("atc contract: %s controller name is required", d.Role)
	}
	if d.StateSchema == 0 {
		return fmt.Errorf("atc contract: %s state schema must be non-zero", d.Role)
	}
	if len(d.Subscriptions) == 0 {
		return fmt.Errorf("atc contract: %s has no subscriptions", d.Role)
	}
	seen := map[InputKind]bool{}
	for _, kind := range d.Subscriptions {
		if !kind.valid() {
			return fmt.Errorf("atc contract: %s subscribes to unknown input %q", d.Role, kind)
		}
		if seen[kind] {
			return fmt.Errorf("atc contract: %s subscribes to %s twice", d.Role, kind)
		}
		seen[kind] = true
	}
	return nil
}

// Supports reports whether the module declared the input kind.
func (d *Definition) Supports(kind InputKind) bool {
	return slices.Contains(d.Subscriptions, kind)
}

// Turn contains an input plus controller-private serialized state. Only the
// owning role knows the schema behind State.
type Turn struct {
	Input        Input
	State        json.RawMessage
	StateVersion uint64
}

// Module is one complete controller vertical slice.
//
// Handle owns interpretation, deterministic policy, observation, phraseology,
// readback and coordination. Reduce owns its private state projection. The
// runtime provides mechanics only.
type Module interface {
	Definition() Definition
	InitialState() json.RawMessage
	Handle(context.Context, Turn) (Outcome, error)
	Reduce(json.RawMessage, []DomainEvent) (json.RawMessage, error)
}
