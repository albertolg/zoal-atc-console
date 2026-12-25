package delivery

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transponder code, reserved from a pool shared by every console so two
// aircraft are not given the same one.
//
// A hash of the flight and the clearance request picks where the pool starts
// looking. It spreads requests across the code space, and a replayed event
// starts from the same candidate.

// squawk is the code this flight holds, taken from the pool when there is one.
//
// It returns the code, whether there is one, and why it is unreserved or
// missing. A facility with no code left cannot issue a clearance.
func (m *Module) squawk(ctx context.Context, input contract.Input, standing string) (string, bool, string) {
	preferred := strings.TrimSpace(standing)
	if preferred == "" {
		// The event ID changes with each clearance request and is stable when
		// that request is replayed. The flight ID alone is an installation ID,
		// and would start every flight that pilot makes at the same code.
		preferred = derivedCode(input.Flight.ID + ":" + input.EventID)
	}
	if m.codes == nil {
		// No pool configured: the code is stable for the request but not
		// guaranteed unique.
		return preferred, true, ""
	}
	code, assigned, err := m.codes.Assign(ctx, input.Flight.ID, preferred)
	switch {
	case err != nil:
		// The pool is unreachable. An unreserved code is better than refusing the
		// clearance, and the returned reason is recorded so an operator can see
		// it.
		return preferred, true, err.Error()
	case !assigned:
		// Every code is held.
		return "", false, "no_code_available"
	}
	return code, true, ""
}

// releaseSquawk gives a code back to the pool when its clearance stops
// standing: the pilot cancelled it, the aircraft never received it, an
// emergency withdrew it, or the flight session ended.
func (m *Module) releaseSquawk(ctx context.Context, input contract.Input, code string) error {
	if m.codes == nil || code == "" {
		return nil
	}
	return m.codes.Release(ctx, input.Flight.ID, code)
}

// derivedCode is where the pool starts looking for a free code. It is
// deterministic, so a replayed request gets the same candidate, but it is not
// unique.
func derivedCode(identity string) string {
	seed := strings.TrimSpace(identity)
	if seed == "" {
		seed = "unidentified"
	}
	hash := fnv.New64a()
	// Rehash past reserved codes. The loop is bounded and deterministic.
	for attempt := 0; attempt < len(contract.ReservedCodes)+1; attempt++ {
		_, _ = hash.Write([]byte(seed))
		code := fmt.Sprintf("%04o", hash.Sum64()%4096)
		if !contract.ReservedCodes[code] {
			return code
		}
		seed = code + ":" + seed
	}
	// Unreachable with the current table. This is not a reserved code either.
	return "4321"
}
