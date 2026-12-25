package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// standard is whose air traffic order this field works to, for words said
// outside a clearance (docs/national-standards.md). A clearance carries its
// own, recorded when it was composed. It is unknown when the field cannot be
// looked up, which selects Delivery's default wording.
func (m *Module) standard(ctx context.Context, input contract.Input) contract.Standard {
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.StandardUnknown
	}
	return field.Standard()
}
