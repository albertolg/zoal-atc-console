package contract

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Guidance is the way a position has cleared an aircraft across the surface,
// as places a cockpit can light: "follow the greens", with a red stop bar
// where the aircraft is to hold short (#1041).
//
// It is a projection of the role's state after a turn, the way a Menu and a
// Plan are, and it decides nothing. It repeats an instruction the pilot has
// already read back, as data, so the lights never say more than the words
// did: the route ends at the hold short, and the stop bar stays lit until the
// position's next projection takes it away. An empty guidance is a position
// with nothing cleared, and takes down whatever it lit before.
//
// Only a role that clears aircraft along the surface offers one. The cockpit
// decides how much of it to light and where the aircraft is along it; it
// never decides whether the aircraft may go.
type Guidance struct {
	// ID is the instruction this lights, so a cockpit can tell a new route
	// from the same one projected again.
	ID string `json:"id,omitempty"`
	// Airport is the field the route is on.
	Airport string `json:"airport,omitempty"`
	// Scenery is the scenery the route was drawn from (Surface.Scenery), for
	// a cockpit to compare with the scenery it is showing.
	Scenery string `json:"scenery,omitempty"`
	// Points are the route in order, from where it was given to where it
	// stops: the aircraft's last stop, or the hold short.
	Points []GuidancePoint `json:"points,omitempty"`
	// Taxiways are the taxiways said, in order, for a cockpit to show beside
	// the lights.
	Taxiways []string `json:"taxiways,omitempty"`
	// Destination is where the route goes, as said: a runway or a stand.
	Destination       string `json:"destination,omitempty"`
	DestinationRunway bool   `json:"destination_runway,omitempty"`
}

// GuidancePoint is one place on a guidance route.
type GuidancePoint struct {
	geo.Point
	// Node is the diagram's own identifier for the place, for logs.
	Node string `json:"node,omitempty"`
	// HoldShort is the runway the aircraft stops before here: a stop bar.
	HoldShort string `json:"hold_short,omitempty"`
}

// Guides is a role that can light the way it cleared an aircraft. Optional:
// a module that does not implement it publishes no guidance.
type Guides interface {
	Guidance(ctx context.Context, turn Turn) (Guidance, error)
}

// IsZero is guidance with nothing lit.
func (g *Guidance) IsZero() bool { return len(g.Points) == 0 }

// Validate refuses guidance a cockpit could not light.
func (g *Guidance) Validate() error {
	if g.IsZero() {
		return nil
	}
	if strings.TrimSpace(g.ID) == "" {
		return fmt.Errorf("atc contract: guidance needs the instruction it lights")
	}
	if len(g.Points) < 2 {
		return fmt.Errorf("atc contract: guidance %s needs two points", g.ID)
	}
	for _, point := range g.Points {
		if !point.Usable() {
			return fmt.Errorf("atc contract: guidance %s runs through nowhere", g.ID)
		}
	}
	return nil
}
