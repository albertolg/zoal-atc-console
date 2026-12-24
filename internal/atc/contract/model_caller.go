package contract

import "context"

type simulatedKey struct{}

// ForSimulated marks a context as a decision about an aircraft the console
// flies. The runtime marks it and the model service reads it, so a real
// pilot's model calls go first and no role has to say who is asking.
func ForSimulated(ctx context.Context) context.Context {
	return context.WithValue(ctx, simulatedKey{}, true)
}

// IsForSimulated is whether a context was marked by ForSimulated. Unmarked
// work is a real pilot's: forgetting the mark costs an AI aircraft nothing and
// never makes a person wait.
func IsForSimulated(ctx context.Context) bool {
	marked, _ := ctx.Value(simulatedKey{}).(bool)
	return marked
}
