package dashboard

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// What a controller is doing now is private to that controller. The dashboard
// learns it the way an operator would — from the events each one committed to
// its outcome stream — and reads only the handful of fields it draws, so a
// role changing its event payload costs a line on this map and nothing else.

// InstructionView is one transmission to this flight.
type InstructionView struct {
	At        time.Time `json:"at"`
	Role      string    `json:"role"`
	Station   string    `json:"station,omitempty"`
	Text      string    `json:"text"`
	Category  string    `json:"category,omitempty"`
	Latitude  float64   `json:"lat,omitempty"`
	Longitude float64   `json:"lon,omitempty"`
	// AltitudeFt is the aircraft's altitude when it was said.
	AltitudeFt float64 `json:"alt_ft,omitempty"`
}

// VectorView is the heading the aircraft was last given.
type VectorView struct {
	Role string `json:"role"`
	// HeadingDeg is magnetic, as said; TrueDeg is what is drawn.
	HeadingDeg int     `json:"heading_deg,omitempty"`
	TrueDeg    float64 `json:"true_deg,omitempty"`
	// Direct is a clearance direct to Toward rather than a heading.
	Direct bool   `json:"direct,omitempty"`
	Toward string `json:"toward,omitempty"`
	// TowardPoint is Toward placed, where it is a fix.
	TowardPoint *RoutePoint `json:"toward_point,omitempty"`
	Text        string      `json:"text,omitempty"`
	At          time.Time   `json:"at"`
	// Line is drawn from the aircraft along the heading, or to the fix.
	Line [][2]float64 `json:"line,omitempty"`
}

// guidance is what the outcome streams say a flight was told, newest wins.
type guidance struct {
	takeoffRunway string
	vector        *VectorView
	arrival       *ProcedureView
	approach      *ProcedureView
	instructions  []InstructionView
}

// guidance reads what every role committed for one flight, oldest first, and
// keeps what still stands. A session ending starts it again: one flight ID
// spans every flight an installation makes.
func (d *Dashboard) guidance(ctx context.Context, flightID string) (guidance, error) {
	var told guidance
	if d.config.Tails == nil {
		return told, nil
	}
	var all []committed
	for _, role := range contract.Roles {
		outcomes, err := d.outcomes(ctx, role)
		if err != nil {
			return told, err
		}
		for _, entry := range outcomes {
			if entry.outcome.FlightID == flightID {
				all = append(all, entry)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	for _, entry := range all {
		outcome := entry.outcome
		for _, event := range outcome.Outcome.Events {
			told.apply(outcome.Role, event, entry.at)
		}
		if tx := outcome.Outcome.Transmission; tx != nil && strings.TrimSpace(tx.Text) != "" {
			told.instructions = append(told.instructions, InstructionView{
				At: entry.at, Role: string(outcome.Role), Station: outcome.StationID,
				Text: tx.Text, Category: string(tx.Category),
			})
		}
	}
	return told, nil
}

// apply reads one committed event for the few facts the map draws.
func (g *guidance) apply(role contract.Role, event contract.DomainEvent, at time.Time) {
	kind := event.Kind
	if strings.HasSuffix(kind, ".flight_session_ended") {
		*g = guidance{}
		return
	}
	var payload struct {
		Vector struct {
			HeadingDeg int    `json:"headingDeg"`
			Toward     string `json:"toward"`
			Direct     bool   `json:"direct"`
			Text       string `json:"text"`
		} `json:"vector"`
		Assignment struct {
			HeadingDeg     int     `json:"headingDeg"`
			HeadingTrueDeg float64 `json:"headingTrueDeg"`
			Text           string  `json:"text"`
		} `json:"assignment"`
		Clearance struct {
			Kind    string `json:"kind"`
			Ident   string `json:"ident"`
			Runway  string `json:"runway"`
			Text    string `json:"text"`
			Initial struct {
				HeadingDeg int     `json:"headingDeg"`
				TrueDeg    float64 `json:"trueDeg"`
			} `json:"initial"`
		} `json:"clearance"`
		Vectoring struct {
			Runway string `json:"runway"`
			Ident  string `json:"ident"`
			Visual bool   `json:"visual"`
		} `json:"vectoring"`
		HeadingDeg int    `json:"headingDeg"`
		Toward     string `json:"toward"`
		Fix        string `json:"fix"`
		Procedure  string `json:"procedure"`
		Transition string `json:"transition"`
		Via        string `json:"via"`
		Text       string `json:"text"`
	}
	if len(event.Payload) > 0 && json.Unmarshal(event.Payload, &payload) != nil {
		return
	}
	switch kind {
	case "tower.clearance_issued":
		if payload.Clearance.Kind == "takeoff" {
			g.takeoffRunway = payload.Clearance.Runway
			if payload.Clearance.Initial.HeadingDeg != 0 {
				g.vector = &VectorView{
					Role: string(role), HeadingDeg: payload.Clearance.Initial.HeadingDeg,
					TrueDeg: payload.Clearance.Initial.TrueDeg, Text: payload.Clearance.Text, At: at,
				}
			}
		}
	case "departure.vector_issued":
		v := payload.Vector
		g.vector = &VectorView{Role: string(role), HeadingDeg: v.HeadingDeg, Toward: v.Toward, Direct: v.Direct, Text: v.Text, At: at}
	case "center.vector_taken":
		g.vector = &VectorView{Role: string(role), HeadingDeg: payload.HeadingDeg, Toward: payload.Toward, At: at}
	case "center.direct_cleared":
		g.vector = &VectorView{Role: string(role), Direct: true, Toward: payload.Fix, Text: payload.Text, At: at}
	case "departure.vector_ended", "center.vector_ended":
		if g.vector != nil && !g.vector.Direct {
			g.vector = nil
		}
	case "approach.altitude_issued":
		if a := payload.Assignment; a.HeadingDeg != 0 {
			g.vector = &VectorView{Role: string(role), HeadingDeg: a.HeadingDeg, TrueDeg: a.HeadingTrueDeg, Text: a.Text, At: at}
		}
	case "center.arrival_cleared":
		g.arrival = &ProcedureView{
			Kind: string(contract.ProcedureSTAR), Ident: payload.Procedure,
			Transition: firstOf(payload.Transition, payload.Via), Source: "cleared", Cleared: true,
		}
	case "approach.vectors_started":
		v := payload.Vectoring
		source := "vectoring"
		if v.Visual {
			source = "vectoring_visual"
		}
		g.approach = &ProcedureView{Kind: string(contract.ProcedureApproach), Ident: v.Ident, Runway: v.Runway, Source: source}
	case "approach.approach_cleared":
		c := payload.Clearance
		source := "cleared"
		if c.Ident == "" {
			source = "cleared_visual"
		}
		g.approach = &ProcedureView{
			Kind: string(contract.ProcedureApproach), Ident: c.Ident, Runway: c.Runway, Source: source, Cleared: true,
		}
		// Cleared for the approach is the end of the vectors.
		g.vector = nil
	case "approach.approach_withdrawn":
		if g.approach != nil {
			g.approach.Cleared = false
		}
	}
}

// placeOnTrail puts each instruction where the aircraft was when it was said.
func placeOnTrail(instructions []InstructionView, trail []flight.TrailPoint) []InstructionView {
	if len(trail) == 0 {
		return instructions
	}
	for i := range instructions {
		at := instructions[i].At
		index := sort.Search(len(trail), func(j int) bool { return !trail[j].At.Before(at) })
		switch {
		case index == len(trail):
			index--
		case index > 0 && at.Sub(trail[index-1].At) < trail[index].At.Sub(at):
			index--
		}
		// An instruction said long before the trail began, or after it
		// stopped, has no place on it.
		if gap := trail[index].At.Sub(at); gap > time.Minute || gap < -time.Minute {
			continue
		}
		instructions[i].Latitude, instructions[i].Longitude = trail[index].LatitudeDeg, trail[index].LongitudeDeg
		instructions[i].AltitudeFt = trail[index].AltitudeFtMSL
	}
	return instructions
}
