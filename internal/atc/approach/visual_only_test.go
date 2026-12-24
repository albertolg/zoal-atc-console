package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// visualOnly is the 08R field publishing no instrument approach at all, in
// weather a visual can be flown in: the visual is the only approach there is.
func visualOnly(t *testing.T) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = nil
	return working(t, approach.Dependencies{
		Model: &contract.AbsentModel{}, Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Sizes: characteristics(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	})
}

// Into Ottawa as the explorer flies it, with no procedures, the arrival was
// told "report Ottawa in sight" thirty-two miles out and then heard nothing:
// no instrument final to vector it for, and too far out for the field to be
// the call expected. Neither side spoke again (#1109). It is vectored for the
// visual (FAA JO 7110.65 7-4-2), shown the field (7-4-3), and the field is the
// call expected once it has been shown, wherever that was.
func TestAnArrivalWithOnlyTheVisualIsVectoredAndShownTheField(t *testing.T) {
	ctx := context.Background()
	h := visualOnly(t)
	start := relativeTo(28, 6, trueCourse08R+180, 9000)
	h.World(start)
	checkIn, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	require.NotNil(t, checkIn.Transmission)
	require.Contains(t, checkIn.Transmission.Text, "in sight")
	require.NoError(t, h.Played(ctx))

	vectors, err := h.Advance(flown).World(start).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, vectors.Transmission, "an arrival with only the visual is not left waiting")
	assert.Contains(t, vectors.Transmission.Text, "vector for visual approach runway zero eight right")
	assert.NotContains(t, vectors.Transmission.Text, "cleared")
	require.NoError(t, h.Played(ctx))
	assigned := approachState(t, h).Assigned
	require.NotNil(t, assigned)
	_, err = h.Press(ctx, "readback:"+readbackKey(t, h))
	require.NoError(t, err)

	// On the heading given, eighteen miles from the field: beyond where it
	// is expected in sight on distance alone, inside where it is shown.
	on := relativeTo(17, 6, assigned.HeadingTrueDeg, 6000)
	shown, err := h.Advance(flown).World(on).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, shown.Transmission)
	assert.Contains(t, shown.Transmission.Text, "o'clock")
	assert.Contains(t, shown.Transmission.Text, "report it in sight")
	require.NoError(t, h.Played(ctx))

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	expected, ok := menu.Expected()
	require.True(t, ok)
	assert.Equal(t, "field_in_sight", expected.Key, "asked for it, so it is the call expected")

	cleared, err := h.Press(ctx, "field_in_sight")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared visual approach runway zero eight right")
}

// readbackKey is the readback the menu offers.
func readbackKey(t *testing.T, h *scenario.Harness) string {
	t.Helper()
	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	for _, item := range menu.Items {
		if key, found := strings.CutPrefix(item.Key, "readback:"); found {
			return key
		}
	}
	t.Fatalf("no readback offered: %+v", menu.Items)
	return ""
}

// Vectored for the visual to a runway with no instrument approach, the
// arrival still flies a downwind that ends: it is given its base, and nothing
// is said about an instrument approach there is none of. Into St-Hubert on 1
// December POE2535 was "vector for visual approach runway two four left",
// which publishes none, and with no final drawn it heard nothing more (#1292).
func TestAVisualWithNoInstrumentApproachIsGivenItsBase(t *testing.T) {
	ctx := context.Background()
	h := visualOnly(t)
	start := relativeTo(-8, 4, trueCourse08R, 3000)
	h.World(start)
	_, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	require.NoError(t, h.Played(ctx))
	_, err = h.Advance(flown).World(start).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Vectoring)

	var said []string
	for _, out := range []float64{-2, 4, 9, 14, 18, 22} {
		require.NoError(t, h.Played(ctx))
		if menu, _, err := h.Menu(ctx); err == nil {
			for _, item := range menu.Items {
				if strings.HasPrefix(item.Key, "readback:") {
					_, err = h.Press(ctx, item.Key)
					require.NoError(t, err)
				}
			}
		}
		r, err := h.Advance(flown).World(relativeTo(out, 4, trueCourse08R+180, 3000)).WorldChanged(ctx, contract.WorldPositionReport, "")
		require.NoError(t, err)
		if r.Transmission != nil {
			said = append(said, r.Transmission.Text)
		}
	}
	require.True(t, approachState(t, h).Vectoring.Base, "given a base: %q", said)
	for _, text := range said {
		assert.NotContains(t, text, "expect  ")
		assert.NotContains(t, text, "cleared  ")
	}
}

// onVisualVectors is an arrival at 250 knots vectored for the visual to the
// runway with no instrument approach, its vector heard and read back.
func onVisualVectors(t *testing.T) *scenario.Harness {
	t.Helper()
	ctx := context.Background()
	h := visualOnly(t)
	start := flying(relativeTo(-10, 4, 250, 8000), "A319", 250)
	h.World(start)
	_, err := h.Press(ctx, "check_in")
	require.NoError(t, err)
	require.NoError(t, h.Played(ctx))
	vectors, err := h.Advance(flown).World(start).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, vectors.Transmission)
	require.Contains(t, vectors.Transmission.Text, "vector for visual approach runway zero eight right")
	require.NoError(t, h.Played(ctx))
	_, err = h.Press(ctx, "readback:"+readbackKey(t, h))
	require.NoError(t, err)
	return h
}

// An arrival on those vectors is slowed behind the one ahead of it, as one
// vectored for an instrument approach is: the final it is sequenced on is the
// runway's own centreline (FAA JO 7110.65 5-7-1).
func TestAVisualWithNoInstrumentApproachIsSlowedForTheSequence(t *testing.T) {
	h := onVisualVectors(t)
	said := downwindWith(t, h, 4)
	assert.Contains(t, strings.Join(said, "\n"), "reduce speed to")
}

// And the arrival ahead on that final is called as the traffic to follow
// (7-4-3 b).
func TestAVisualWithNoInstrumentApproachIsShownTheTrafficToFollow(t *testing.T) {
	h := onVisualVectors(t)
	said := downwindWith(t, h, 4)
	assert.Contains(t, strings.Join(said, "\n"), "traffic to follow")
}

// downwindWith flies the downwind with an arrival already on the final, and
// returns what was said on the way.
func downwindWith(t *testing.T, h *scenario.Harness, leaderNM float64) []string {
	t.Helper()
	ctx := context.Background()
	var said []string
	for _, out := range []float64{2, 4, 6, 8} {
		world := withLeader(flying(relativeTo(out, 4, trueCourse08R+180, 3000), "A319", 250), leaderNM)
		result, err := h.Advance(flown).World(world).WorldChanged(ctx, contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission == nil {
			continue
		}
		said = append(said, result.Transmission.Text)
		require.NoError(t, h.Played(ctx))
		if menu, _, err := h.Menu(ctx); err == nil {
			for _, item := range menu.Items {
				if strings.HasPrefix(item.Key, "readback:") {
					_, err = h.Press(ctx, item.Key)
					require.NoError(t, err)
				}
			}
		}
	}
	return said
}
