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

// A push ends with the tail swung out along the taxiway, so the nose faces the
// way the aircraft will taxi. It can stop up to motion.PushSwingM past the
// junction it was pushed to, and there the push is over and the taxi call is
// expected.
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

	// The furthest a push ends: the full swing, tail first along the taxiway.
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

	// Still moving at the push speed, the aircraft is on the tug.
	world.Ownship.GroundspeedKts = motion.PushKts
	h.World(world)
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Empty(t, expectedKey(menu), "still moving, the push is not over")
}

// Being on its own stand means the tug is still connected. Stopping beside
// another gate's point at the end of the push does not, so the push is over
// there.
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

	// On its own stand, the tug is still being connected.
	h.World(atGate())
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Empty(t, expectedKey(menu))
}
