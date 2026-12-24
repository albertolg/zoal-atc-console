package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A push ends with the tail swung out along the taxiway, past the junction
// it was pushed to, so the nose faces the way the aircraft will taxi: up to
// motion.PushSwingM where the push runs straight on. Out of Ottawa's Gate 16
// on 28 November ACA465 was pushed, swung and stopped 29.8 metres past the
// end of its push, and Ground, which took anything over 25 metres from the
// end to be the tug still pushing, never expected the call for taxi: the AI
// pilot waited for it at the gate for good.
func TestAPushSwungOntoTheTaxiwayIsOver(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(atGate())

	approved, err := h.Press(ctx, "pushback")
	require.NoError(t, err)
	push := pushbackElement(t, approved.Transmission)
	require.NotNil(t, push.FacingDeg)
	end := push.Route[len(push.Route)-1]
	junction := geo.At(end.LatitudeDeg, end.LongitudeDeg)

	// The furthest a push ends: the full swing, tail first along the
	// taxiway, the way Ottawa's ran.
	tail := *push.FacingDeg + 180
	swung := junction.Ahead(tail, motion.PushSwingM/1852, time.Hour)
	require.InDelta(t, motion.PushSwingM, swung.SurfaceMeters(junction), 0.5)

	world := atGate()
	world.Ownship.LatitudeDeg, world.Ownship.LongitudeDeg = swung.LatitudeDeg, swung.LongitudeDeg
	world.Ownship.HeadingDeg, world.Ownship.GroundspeedKts = *push.FacingDeg, 0
	h.World(world)
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "taxi_departure", expectedKey(menu),
		"pushed, swung and stopped %.0f m past the junction, the pilot asks for the taxi", motion.PushSwingM)

	// Short of the swing it is still the tug's.
	world.Ownship.GroundspeedKts = motion.PushKts
	h.World(world)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Empty(t, expectedKey(menu), "still moving, the push is not over")
}

// A push that ends beside another gate's point is over all the same. Out of
// Ottawa's Gate 28 on 29 November Porter 277 was pushed back and stopped 34
// metres from Gate 30's point. Ground read "standing on a stand" as the tug
// still being connected, whichever stand it was, never expected the call for
// taxi, and the aircraft sat holding Gate 28's lead-in for twelve minutes; the
// next arrival offered Gate 28 was told to hold for traffic.
func TestAPushThatEndsBesideAnotherGateIsOver(t *testing.T) {
	ctx := context.Background()
	beside := faaComplex()
	a1 := geo.At(places["a1"][0], places["a1"][1])
	gate14 := a1.Ahead(90, 25.0/1852, time.Hour)
	beside.Nodes = append(beside.Nodes, contract.SurfaceNode{
		ID: "FAA_COMPLEX_GATE14", Kind: contract.SurfaceParking, Name: "Gate 14",
		LatitudeDeg: gate14.LatitudeDeg, LongitudeDeg: gate14.LongitudeDeg,
	})
	beside.Edges = append(beside.Edges, contract.SurfaceEdge{From: "FAA_COMPLEX_GATE14", To: "FAA_COMPLEX_A1"})
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: &contract.AbsentModel{}, Stations: stations(), Field: working("14"),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			return beside, airport == "FAA-COMPLEX", nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.World(atGate())

	approved, err := h.Press(ctx, "pushback")
	require.NoError(t, err)
	push := pushbackElement(t, approved.Transmission)
	assert.Equal(t, "Gate 12", push.Fix)

	h.World(pushedTo(*push.FacingDeg))
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "taxi_departure", expectedKey(menu),
		"stopped at the end of its push, 25 m from Gate 14's point, the pilot asks for the taxi")

	// Still on its own stand, the tug is still being connected.
	h.World(atGate())
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Empty(t, expectedKey(menu))
}
