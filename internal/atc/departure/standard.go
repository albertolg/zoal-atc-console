package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// standard is whose air traffic order this field works to, read from the
// country it publishes (docs/national-standards.md). A field this position
// cannot look up is unknown, and keeps the wording Departure has always used.
func (m *Module) standard(ctx context.Context, input contract.Input) contract.Standard {
	field, _ := m.field(ctx, input)
	return field.Standard()
}
