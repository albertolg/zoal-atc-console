package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// airportFor is the field this position works, or none when it cannot be
// looked up. Levels are said against it: its transition altitude says whether
// a level is a flight level, and its country which words are used.
func (m *Module) airportFor(ctx context.Context, input contract.Input) contract.Airport {
	field, _ := m.field(ctx, input)
	return field
}

// standard is whose air traffic order this field works to, read from the
// country it publishes (docs/national-standards.md). A field that cannot be
// looked up has an unknown standard, which keeps the default wording.
func (m *Module) standard(ctx context.Context, input contract.Input) contract.Standard {
	airport := m.airportFor(ctx, input)
	return airport.Standard()
}
