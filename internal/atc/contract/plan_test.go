package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A plan is what a position intends to do with one flight next, drawn as
// places. It exists because what a controller would do is otherwise invisible
// until it does it, so the one thing it must never do is be undrawable: a mark
// with no kind the dashboard cannot label, or a place that is nowhere.
func TestAPlanIsRefusedUnlessTheDashboardCouldDrawIt(t *testing.T) {
	toronto := geo.At(43.65, -79.62)
	somewhere := geo.At(45.5, -73.6)

	for _, test := range []struct {
		name string
		plan contract.Plan
		zero bool
		want string
	}{
		{
			name: "a position with nothing in mind",
			plan: contract.Plan{},
			zero: true,
		}, {
			name: "a top of descent",
			plan: contract.Plan{Marks: []contract.PlanMark{
				{Kind: "top_of_descent", Label: "TOP OF DESCENT", Point: toronto, AltitudeFt: 11_000, DueInNM: contract.Due(42.36)},
			}},
		}, {
			name: "a final approach course",
			plan: contract.Plan{Lines: []contract.PlanLine{
				{Kind: "final", Label: "I05", Points: []geo.Point{somewhere, toronto}},
			}},
		}, {
			name: "a mark with nothing to call it",
			plan: contract.Plan{Marks: []contract.PlanMark{{Point: toronto}}},
			want: "atc contract: plan mark needs a kind",
		}, {
			name: "a mark that is nowhere",
			plan: contract.Plan{Marks: []contract.PlanMark{{Kind: "crossing"}}},
			want: `atc contract: plan mark "crossing" is nowhere`,
		}, {
			name: "a line with one point is not a course",
			plan: contract.Plan{Lines: []contract.PlanLine{
				{Kind: "final", Points: []geo.Point{toronto}},
			}},
			want: "atc contract: plan line needs a kind and two points",
		}, {
			name: "a line with nothing to call it",
			plan: contract.Plan{Lines: []contract.PlanLine{
				{Points: []geo.Point{toronto, somewhere}},
			}},
			want: "atc contract: plan line needs a kind and two points",
		}, {
			name: "a line running through nowhere",
			plan: contract.Plan{Lines: []contract.PlanLine{
				{Kind: "downwind", Points: []geo.Point{toronto, {}}},
			}},
			want: `atc contract: plan line "downwind" runs through nowhere`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := test.plan
			assert.Equal(t, test.zero, plan.IsZero())
			if test.want == "" {
				assert.NoError(t, plan.Validate())
				return
			}
			assert.EqualError(t, plan.Validate(), test.want)
		})
	}
}

// A distance to a mark is shown on a dashboard, and a hundredth of a mile is
// not a distance a controller recognises. It is rounded to a tenth where it is
// made, so every seat shows the same number rather than each truncating its
// own way.
func TestADistanceToAMarkIsRoundedToATenth(t *testing.T) {
	for _, test := range []struct {
		nm   float64
		want float64
	}{
		{42.36, 42.4},
		{42.34, 42.3},
		{42.35, 42.4},
		{12, 12},
		{0.04, 0},
		{0, 0},
		// A mark behind the aircraft is a negative distance, and rounding must
		// not turn it into a positive one.
		{-1.26, -1.3},
	} {
		due := contract.Due(test.nm)
		assert.NotNil(t, due)
		assert.InDelta(t, test.want, *due, 1e-9)
	}

	// Half a mile is a tenth either way, so nothing is lost.
	assert.InDelta(t, 0.5, *contract.Due(0.5), 1e-9)
}
