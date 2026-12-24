package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// airportFor is the field this position works, or none when it cannot be
// looked up. It is what a level is said against: its transition altitude says
// whether a level is a flight level, and its country whose words say it.
func (m *Module) airportFor(ctx context.Context, input contract.Input) contract.Airport {
	field, _ := m.field(ctx, input)
	return field
}

// standard is whose air traffic order this field works to, read from the
// country it publishes (docs/national-standards.md). A field this position
// cannot look up is unknown, and keeps the wording Approach has always used.
func (m *Module) standard(ctx context.Context, input contract.Input) contract.Standard {
	airport := m.airportFor(ctx, input)
	return airport.Standard()
}
