package flight

import (
	"context"
	"strings"
)

// Airports answers the identifier this console files an airport under.
//
// The simulator names the field an aircraft is at from its own scenery, which
// is not part of a navigation cycle and may still use an identifier the cycle
// has replaced (KPBI for the field that is now KDJT). The record holds the
// console's identifier, so every comparison downstream is between two of the
// same.
type Airports interface {
	CurrentAirport(ctx context.Context, ident string) (string, error)
}

// currentAirport is the console's identifier for the airport the simulator
// named, or the simulator's own when there is no answer: a dataset that cannot
// be read costs the rename, never the position report.
func (p *Projector) currentAirport(ctx context.Context, reported string) string {
	if p.airports == nil || strings.TrimSpace(reported) == "" {
		return reported
	}
	current, err := p.airports.CurrentAirport(ctx, reported)
	if err != nil || current == "" {
		if err != nil {
			p.log.Debug("airport identifier not resolved", "airport", reported, "error", err)
		}
		return reported
	}
	return current
}
