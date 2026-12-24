package contract

import (
	"encoding/json"
	"fmt"
)

// EncodeState is a role's private state as it is kept. A state that cannot be
// written is a programming error, and panics.
func EncodeState(role Role, state any) json.RawMessage {
	body, err := json.Marshal(state)
	if err != nil {
		panic(fmt.Sprintf("%s: encode state: %v", role, err))
	}
	return body
}

// DecodeState reads a role's private state back, refusing one written under a
// schema other than the role's own.
func DecodeState[S any](role Role, raw json.RawMessage, schema uint16, schemaOf func(*S) uint16) (S, error) {
	var state, none S
	if err := json.Unmarshal(raw, &state); err != nil {
		return none, fmt.Errorf("%s: decode private state: %w", role, err)
	}
	if held := schemaOf(&state); held != schema {
		return none, fmt.Errorf("%s: state schema %d, want %d", role, held, schema)
	}
	return state, nil
}
