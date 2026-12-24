package dashboard

import (
	"context"
	"time"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// ControllerPlans is what each position intends for a flight, as it stood
// after that position's last turn.
type ControllerPlans interface {
	Plans(ctx context.Context, flightID string) ([]atcruntime.PlanRecord, error)
}

// planFresh is how old a position's plan may be and still be drawn: a
// position working an aircraft plans again every couple of seconds, so one
// older than this is a position that has stopped working it.
const planFresh = time.Minute

// PlanView is one position's plan.
type PlanView struct {
	Role    string         `json:"role"`
	Station string         `json:"station,omitempty"`
	At      time.Time      `json:"at"`
	Marks   []PlanMarkView `json:"marks,omitempty"`
	Lines   []PlanLineView `json:"lines,omitempty"`
}

// PlanMarkView is a plan's mark, placed.
type PlanMarkView struct {
	Kind       string   `json:"kind"`
	Label      string   `json:"label,omitempty"`
	Latitude   float64  `json:"lat"`
	Longitude  float64  `json:"lon"`
	AltitudeFt int      `json:"alt_ft,omitempty"`
	DueInNM    *float64 `json:"due_in_nm,omitempty"`
}

// PlanLineView is a plan's line as [latitude, longitude] points.
type PlanLineView struct {
	Kind   string       `json:"kind"`
	Label  string       `json:"label,omitempty"`
	Points [][2]float64 `json:"points"`
}

// plansOf is every fresh, non-empty plan, newest first.
func plansOf(records []atcruntime.PlanRecord, now time.Time) []PlanView {
	var out []PlanView
	for _, record := range records {
		if record.Plan.IsZero() || now.Sub(record.At) > planFresh {
			continue
		}
		plan := PlanView{Role: string(record.Role), Station: record.StationID, At: record.At}
		for _, mark := range record.Plan.Marks {
			plan.Marks = append(plan.Marks, PlanMarkView{
				Kind: mark.Kind, Label: mark.Label, Latitude: mark.Point.LatitudeDeg, Longitude: mark.Point.LongitudeDeg,
				AltitudeFt: mark.AltitudeFt, DueInNM: mark.DueInNM,
			})
		}
		for _, line := range record.Plan.Lines {
			drawn := PlanLineView{Kind: line.Kind, Label: line.Label}
			for _, point := range line.Points {
				drawn.Points = append(drawn.Points, [2]float64{point.LatitudeDeg, point.LongitudeDeg})
			}
			plan.Lines = append(plan.Lines, drawn)
		}
		out = append(out, plan)
	}
	return out
}
