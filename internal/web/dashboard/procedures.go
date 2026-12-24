package dashboard

import (
	"context"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ProcedureView is a published procedure drawn as it would be flown.
type ProcedureView struct {
	Kind       string `json:"kind"`
	Ident      string `json:"ident,omitempty"`
	Transition string `json:"transition,omitempty"`
	Runway     string `json:"runway,omitempty"`
	// Source is where the dashboard learned it: "strip", "cleared", "filed",
	// "vectoring" or "cleared_visual".
	Source  string       `json:"source"`
	Cleared bool         `json:"cleared,omitempty"`
	Points  []RoutePoint `json:"points,omitempty"`
}

// placeLegs draws a procedure's legs: each fix placed nearest the one before
// it, because idents repeat across the world.
func (d *Dashboard) placeLegs(ctx context.Context, legs []contract.ProcedureLeg, latitude, longitude float64) []RoutePoint {
	if d.config.Fixes == nil {
		return nil
	}
	var out []RoutePoint
	for _, leg := range legs {
		if leg.Vectored() {
			if n := len(out); n > 0 {
				out[n-1].Vectored = true
			}
			continue
		}
		if leg.Fix == "" {
			continue
		}
		fix, ok, err := d.config.Fixes.Fix(ctx, leg.Fix, latitude, longitude)
		if err != nil || !ok {
			continue
		}
		out = append(out, RoutePoint{
			Ident: leg.Fix, Latitude: fix.LatitudeDeg, Longitude: fix.LongitudeDeg,
			AltitudeFt: leg.AltitudeFt, AltitudeRule: leg.AltitudeRule, SpeedKts: leg.SpeedKts,
		})
		latitude, longitude = fix.LatitudeDeg, fix.LongitudeDeg
	}
	return out
}

// filedArrival is the arrival the route string ends on, where the destination
// publishes it.
func filedArrival(destination contract.Airport, route string) *ProcedureView {
	tokens := strings.Fields(strings.ToUpper(route))
	for _, field := range slices.Backward(tokens) {
		token, _, _ := strings.Cut(field, ".")
		if _, ok := find(destination, contract.ProcedureSTAR, token); ok {
			return &ProcedureView{Kind: string(contract.ProcedureSTAR), Ident: token, Source: "filed"}
		}
	}
	return nil
}

// transitionOf is the transition the route joins a procedure at: the fix the
// route names just before it, where the procedure publishes it.
func transitionOf(procedure contract.Procedure, route string) string {
	tokens := strings.Fields(strings.ToUpper(route))
	for i, token := range tokens {
		if !strings.EqualFold(strings.SplitN(token, ".", 2)[0], procedure.Ident) || i == 0 {
			continue
		}
		before := tokens[i-1]
		for _, transition := range procedure.Transitions {
			if strings.EqualFold(transition, before) {
				return transition
			}
		}
	}
	return ""
}

func find(airport contract.Airport, kind contract.ProcedureKind, ident string) (contract.Procedure, bool) {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return contract.Procedure{}, false
	}
	for _, procedure := range airport.Procedures {
		if procedure.Kind == kind && strings.EqualFold(procedure.Ident, ident) {
			return procedure, true
		}
	}
	return contract.Procedure{}, false
}
