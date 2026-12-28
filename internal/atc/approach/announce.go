package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// announceRunwayChange tells everybody on the frequency that the field has
// changed runway: "attention all aircraft, runway change, runway zero seven now
// in use". Activation chooses one aircraft to say it through, so it is said
// once per position rather than once per aircraft. Whatever this position had
// to say to that aircraft follows in the same transmission. The runway is the
// field's, as a broadcast names it.
func (m *Module) announceRunwayChange(ctx context.Context, input contract.Input, outcome contract.Outcome) contract.Outcome {
	runways, changed := contract.RunwaysToAnnounce(ctx, m.inUse, input)
	if !changed {
		return outcome
	}
	words := line("runways_change_all", "runways", contract.SaidFieldRunways(runways, spokenRunway, line))
	if runway, one := runways.One(); one {
		words = line("runway_change_all", "runway", spokenRunway(runway))
	}
	return contract.Announcing(outcome, contract.RoleApproach, input, words)
}
