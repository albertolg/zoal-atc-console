package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// announceRunwayChange tells everybody on the frequency that the runway in use
// has changed, through the one aircraft activation chose to carry it:
// "attention all aircraft, runway change, runway zero seven now in use". Every
// aircraft tuned here hears that transmission, so it is said once per position
// rather than once per aircraft. Whatever this position had to say to the
// aircraft itself follows in the same transmission.
func (m *Module) announceRunwayChange(ctx context.Context, input contract.Input, outcome contract.Outcome) contract.Outcome {
	runways, changed := contract.RunwaysToAnnounce(ctx, m.configuration, input)
	if !changed {
		return outcome
	}
	words := line("runways_change_all", "runways", contract.SaidFieldRunways(runways, spokenRunway, line))
	if runway, one := runways.One(); one {
		words = line("runway_change_all", "runway", spokenRunway(runway))
	}
	return contract.Announcing(outcome, contract.RoleTower, input, words)
}
