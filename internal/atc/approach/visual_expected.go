package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The visual approach, expected.
//
// In the United States a field reporting visual conditions is run on visual
// approaches: the ATIS says "expect visual approach", the controller says it
// with the identification, and the clearance follows the pilot reporting the
// airport in sight. Controllers use them whenever the weather allows because
// they move traffic (FAA JO 7110.65 7-4-2). An arrival told to expect the ILS
// into a clear afternoon at a US field is being briefed for an approach nobody
// there is flying.
//
// Elsewhere the instrument approach stays the expectation: visual approaches
// are flown, but a pilot asks for one rather than being told to expect it, and
// this position still clears one when the pilot reports the field (visual).
// And in instrument conditions everywhere the expectation is the ILS where the
// runway has one, an RNAV where it does not, or what the pilot asked for.

// visualExpected reports a US field in visual conditions on its own fresh
// report: the field whose arrivals expect the visual approach.
func (m *Module) visualExpected(ctx context.Context, input contract.Input, field contract.Airport) bool {
	if field.Standard() != contract.StandardFAA {
		return false
	}
	observation, fresh := m.observed(ctx, input)
	return fresh && visualConditions(observation)
}
