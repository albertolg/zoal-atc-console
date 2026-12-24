package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// standard is whose air traffic order this field works to, read from the
// country it publishes (docs/national-standards.md). A field this position
// cannot look up is unknown, and keeps the wording Tower has always used.
func (m *Module) standard(ctx context.Context, input contract.Input) contract.Standard {
	airport, found := m.airport(ctx, input)
	if !found {
		return contract.StandardUnknown
	}
	return airport.Standard()
}
