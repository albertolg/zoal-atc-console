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

// A route the cockpit cannot light is worse than none: it lights the places that
// do resolve and leaves the aircraft taxiing toward a gap in the greens. And an
// empty guidance is not an error but the way a position takes down what it lit
// before, so it has to pass.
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
			// One point is a light with nothing to go to. The aircraft is told
			// where it is, not where to go.
			name:   "a single place",
			break_: func(guidance *contract.Guidance) { guidance.Points = guidance.Points[:1] },
			want:   "atc contract: guidance turn-1 needs two points",
		}, {
			// A point off the diagram is a place the scenery has no light at,
			// so the cockpit lights what it can and the rest is grass.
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

// Nothing cleared is the position saying so, not a broken projection: the next
// one takes the greens down.
func TestNothingClearedIsGuidanceThatTakesTheLightsDown(t *testing.T) {
	var nothing contract.Guidance
	assert.True(t, nothing.IsZero())
	assert.NoError(t, nothing.Validate(), "a position with nothing cleared is not an error")

	assert.True(t, (&contract.Guidance{ID: "turn-2"}).IsZero(),
		"a route with no places in it lights nothing, whatever it is named")

	lit := route()
	assert.False(t, lit.IsZero())
}
