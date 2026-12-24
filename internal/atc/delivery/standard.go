package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// standard is whose air traffic order this field works to, for words said
// outside a clearance (docs/national-standards.md). A clearance carries its
// own, recorded when it was composed. A field this position cannot look up is
// unknown, and keeps the wording Delivery has always used.
func (m *Module) standard(ctx context.Context, input contract.Input) contract.Standard {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.StandardUnknown
	}
	return field.Standard()
}
