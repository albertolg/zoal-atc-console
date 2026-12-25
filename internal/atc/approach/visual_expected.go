package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The visual approach, expected.
//
// In the United States a field reporting visual conditions is run on visual
// approaches, because they move traffic (FAA JO 7110.65 7-4-2): the controller
// says to expect one with the identification, and the clearance follows the
// pilot reporting the airport in sight.
//
// Elsewhere the instrument approach stays the expectation, and a visual is
// cleared when the pilot reports the field (visual). In instrument conditions
// everywhere the expectation is the ILS where the runway has one, an RNAV
// where it does not, or what the pilot asked for.

// visualExpected reports a US field in visual conditions on its own fresh
// report: the field whose arrivals expect the visual approach.
func (m *Module) visualExpected(ctx context.Context, input contract.Input, field contract.Airport) bool {
	if field.Standard() != contract.StandardFAA {
		return false
	}
	observation, fresh := m.observed(ctx, input)
	return fresh && visualConditions(observation)
}
