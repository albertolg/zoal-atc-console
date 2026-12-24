package contract

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Plan is what a position intends to do with one flight next, drawn as places:
// where it will start an arrival down, the downwind it will turn in from, the
// heading it will put a departure on. It is read from the role's state after a
// turn, the way a Menu is, and it is the role's own geometry — the dashboard
// draws it and never works it out again.
//
// It decides nothing and goes nowhere near the aircraft. It exists because
// what a controller would do is otherwise invisible until it does it: a late
// descent shows up only as a transmission given too late, with nothing to say
// where the position thought the top of descent was. An empty plan is a
// position with nothing in mind, which is most of them.
type Plan struct {
	Marks []PlanMark `json:"marks,omitempty"`
	Lines []PlanLine `json:"lines,omitempty"`
}

// PlanMark is one place in a plan.
type PlanMark struct {
	// Kind is the role's own name for it: "top_of_descent", "crossing",
	// "turn_base". The dashboard shows it, never reads meaning into it.
	Kind  string    `json:"kind"`
	Label string    `json:"label,omitempty"`
	Point geo.Point `json:"point"`
	// AltitudeFt is the level the plan has the aircraft at there, zero for
	// none.
	AltitudeFt int `json:"altitude_ft,omitempty"`
	// DueInNM is how many more miles the aircraft flies before the position
	// acts here, zero or less for now; omitted where the mark is not a
	// moment.
	DueInNM *float64 `json:"due_in_nm,omitempty"`
}

// PlanLine is a path in a plan: a final approach course, a downwind, a
// planned heading.
type PlanLine struct {
	Kind   string      `json:"kind"`
	Label  string      `json:"label,omitempty"`
	Points []geo.Point `json:"points"`
}

// Planners is a role that can say what it intends. Optional: a module that
// does not implement it publishes no plan.
type Planners interface {
	Plan(ctx context.Context, turn Turn) (Plan, error)
}

// IsZero is a plan with nothing in it.
func (p *Plan) IsZero() bool { return len(p.Marks) == 0 && len(p.Lines) == 0 }

// Validate refuses a plan the dashboard could not draw.
func (p *Plan) Validate() error {
	for _, mark := range p.Marks {
		if strings.TrimSpace(mark.Kind) == "" {
			return fmt.Errorf("atc contract: plan mark needs a kind")
		}
		if !mark.Point.Usable() {
			return fmt.Errorf("atc contract: plan mark %q is nowhere", mark.Kind)
		}
	}
	for _, line := range p.Lines {
		if strings.TrimSpace(line.Kind) == "" || len(line.Points) < 2 {
			return fmt.Errorf("atc contract: plan line needs a kind and two points")
		}
		for _, point := range line.Points {
			if !point.Usable() {
				return fmt.Errorf("atc contract: plan line %q runs through nowhere", line.Kind)
			}
		}
	}
	return nil
}

// Due is a distance for a mark's DueInNM, rounded to a tenth of a mile.
func Due(nm float64) *float64 {
	rounded := math.Round(nm*10) / 10
	return &rounded
}
