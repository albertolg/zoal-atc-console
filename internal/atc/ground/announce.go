package ground

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// announceRunwayChange tells everybody on the frequency that the field has
// turned round, through the one aircraft activation chose to say it through
// (#1237): "attention all aircraft, runway change, runway zero seven now in
// use". Every aircraft tuned here hears what is said to this one, so it is
// said once per position rather than once per aircraft. Whatever this
// position had to say to the aircraft itself follows it in the same
// transmission; the runway is the field's, as a broadcast names it.
func (m *Module) announceRunwayChange(ctx context.Context, input contract.Input, outcome contract.Outcome) contract.Outcome {
	runway, changed := contract.RunwayToAnnounce(ctx, m.configuration, input)
	if !changed {
		return outcome
	}
	return contract.Announcing(outcome, contract.RoleGround, input, line("runway_change_all", "runway", spokenRunway(runway)))
}
