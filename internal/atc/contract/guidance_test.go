package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

func point(node string, lat, lon float64) contract.GuidancePoint {
	return contract.GuidancePoint{Point: geo.At(lat, lon), Node: node}
}

func route() *contract.Guidance {
	guidance := &contract.Guidance{
		ID:                "turn-1",
		Airport:           "CYYZ",
		Destination:       "24R",
		Taxiways:          []string{"B", "E"},
		DestinationRunway: true,
		Points: []contract.GuidancePoint{
			point("GATE12", 43.6773, -79.6306),
			point("B", 43.6770, -79.6200),
			point("HOLD24R", 43.6751, -79.6100),
		},
	}
	return guidance
}

// A route the cockpit can light only in part would leave a gap in the lights,
// so it is refused whole. An empty guidance is valid: it takes down what was
// lit before.
func TestAGuidanceIsRefusedUnlessEveryPlaceCouldBeLit(t *testing.T) {
	assert.NoError(t, route().Validate())

	for _, test := range []struct {
		name   string
		break_ func(guidance *contract.Guidance)
		want   string
	}{
		{
			name:   "the instruction it lights is not named",
			break_: func(guidance *contract.Guidance) { guidance.ID = "   " },
			want:   "atc contract: guidance needs the instruction it lights",
		}, {
			// One point is not a route.
			name:   "a single place",
			break_: func(guidance *contract.Guidance) { guidance.Points = guidance.Points[:1] },
			want:   "atc contract: guidance turn-1 needs two points",
		}, {
			// A point off the diagram has no light in the scenery.
			name:   "a place off the end of the diagram",
			break_: func(guidance *contract.Guidance) { guidance.Points[1] = point("B", 91, -79.6) },
			want:   "atc contract: guidance turn-1 runs through nowhere",
		}, {
			name:   "a place at null island",
			break_: func(guidance *contract.Guidance) { guidance.Points[2] = point("HOLD24R", 0, 0) },
			want:   "atc contract: guidance turn-1 runs through nowhere",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			guidance := route()
			test.break_(guidance)
			assert.EqualError(t, guidance.Validate(), test.want)
		})
	}
}

// Nothing cleared is a valid guidance, and takes the lights down.
func TestNothingClearedIsGuidanceThatTakesTheLightsDown(t *testing.T) {
	var nothing contract.Guidance
	assert.True(t, nothing.IsZero())
	assert.NoError(t, nothing.Validate(), "a position with nothing cleared is not an error")

	assert.True(t, (&contract.Guidance{ID: "turn-2"}).IsZero(),
		"a route with no places in it lights nothing, whatever it is named")

	lit := route()
	assert.False(t, lit.IsZero())
}
