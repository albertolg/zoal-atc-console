package delivery

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The transponder code, and how this controller stopped deciding it alone.
//
// It used to be derived from the flight's identity, and the price was stated
// rather than hidden: every console agreed without coordinating, a restart gave
// the same aircraft the same code, and two aircraft could be given one code.
//
// In practice the price was higher than the statement. The flight ID is the
// plugin's installation ID, which names a configuration file and never changes,
// so one pilot was assigned one code for every flight they ever made, and any
// two installations either always collided or never did. A code that cannot
// vary cannot identify a flight over time, and it was noticed from the cockpit
// long before it was noticed here.
//
// So the code comes from a shared pool now. What survives of the derivation is
// where the pool starts looking: it spreads clearance requests across the
// space instead of contending on one candidate, while an exact event replay
// still asks for the same candidate.

// squawk is the code this flight holds, taken from the pool when there is one.
//
// The three returns are the code, whether there is one, and why not. A facility
// with nothing left to assign cannot issue a clearance — there is no element to
// put in it — and saying so is the only honest answer.
func (m *Module) squawk(ctx context.Context, input contract.Input, standing string) (string, bool, string) {
	preferred := strings.TrimSpace(standing)
	if preferred == "" {
		// Event identity changes with a new clearance request but is stable when
		// that exact request is replayed. The flight ID is an installation ID, so
		// using it alone gave the same pilot 0260 on every flight forever.
		preferred = derivedCode(input.Flight.ID + ":" + input.EventID)
	}
	if m.codes == nil {
		// No pool configured. The derivation is what this controller did before
		// one existed: a code, stable for the flight, and unique only by luck.
		return preferred, true, ""
	}
	code, assigned, err := m.codes.Assign(ctx, input.Flight.ID, preferred)
	switch {
	case err != nil:
		// The pool is unreachable. Falling back to the derivation is exactly
		// what this controller did on every clearance until now, so it is a
		// known quantity rather than a new risk — and it is better than
		// refusing a clearance to a pilot because a shared store blinked. The
		// event is how an operator finds out that a code went out unreserved.
		return preferred, true, err.Error()
	case !assigned:
		// Every code is held. That is a real state at a busy facility and it is
		// not an error; there is simply nothing to assign.
		return "", false, "no_code_available"
	}
	return code, true, ""
}

// releaseSquawk gives a code back to the pool.
//
// Called where a clearance stops standing: the pilot gave it back, the aircraft
// never received it, an emergency withdrew it, or the flight session it
// belonged to ended. A code nobody is squawking is a code the next aircraft
// should be able to have.
func (m *Module) releaseSquawk(ctx context.Context, input contract.Input, code string) error {
	if m.codes == nil || code == "" {
		return nil
	}
	return m.codes.Release(ctx, input.Flight.ID, code)
}

// derivedCode is where the pool starts looking for a free code.
//
// It is the old assignment, kept for what it was always good at. Two requests
// start their search in different places rather than contending on the same
// first candidate, and replaying one request reaches the same answer. It is no
// longer the answer, because being spread out is not the same as being unique.
func derivedCode(identity string) string {
	seed := strings.TrimSpace(identity)
	if seed == "" {
		seed = "unidentified"
	}
	hash := fnv.New64a()
	// Bounded and deterministic. Every reserved code is stepped over by
	// rehashing, so the same flight always arrives at the same answer.
	for attempt := 0; attempt < len(contract.ReservedCodes)+1; attempt++ {
		_, _ = hash.Write([]byte(seed))
		code := fmt.Sprintf("%04o", hash.Sum64()%4096)
		if !contract.ReservedCodes[code] {
			return code
		}
		seed = code + ":" + seed
	}
	// Unreachable with the table above, and still not a reserved code if the
	// table ever grows past the loop.
	return "4321"
}
