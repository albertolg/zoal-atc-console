package approach_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// stream is a US field in visual conditions landing on 08R, and on 08L beside it unless
// it is alone, with arrivals out along the 08R final.
type stream struct {
	alone bool
	// ahead of them are for 08R and beside for 08L.
	ahead, beside int
}

func (s *stream) InUse(_ context.Context, _ string, query contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	use := contract.RunwayInUse{Runway: "08R", Arrivals: []string{"08R", "08L"}}
	if s.alone {
		use.Arrivals = use.Arrivals[:1]
	}
	if len(query.FlightID) > 0 && query.FlightID[0] == 'L' {
		use.Runway = "08L"
	}
	return use, true, nil
}

// world is the arrival thirty miles out with the others ahead of it.
func (s *stream) world() contract.WorldView {
	world := relativeTo(30, 6, trueCourse08R, 9000)
	for i := range s.ahead + s.beside {
		track := arrivalOnFinal("A320", 6+float64(i)*2, 3000)
		runway := "R"
		if i >= s.ahead {
			runway = "L"
		}
		track.FlightID = fmt.Sprintf("%s%d", runway, i)
		track.ID = "participant:" + track.FlightID
		world.Tracks = append(world.Tracks, track)
	}
	return world
}

// calls is the arrival's first call there, and what it is told.
func (s *stream) calls(t *testing.T, turns ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	deps := at08R(&speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)}, usField(ils08R), threshold08R)
	deps.Surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{threshold08R, farEnd()}}, parallelTo08R("08L", 1)}}, true, nil
	})
	deps.Field = s
	h := working(t, deps)
	return h, pilotSaysAt(t, h, s.world(), "approach, test one two three with you")
}

func pilotSaysAt(t *testing.T, h *scenario.Harness, world contract.WorldView, words string) string {
	t.Helper()
	result, err := h.World(world).Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission.Text
}

// At a simulated O'Hare on 30 December 109 of 125 arrivals reported the field they had
// been told to look for, and 7 were cleared for the visual.
func TestBehindAStreamToParallelsTheILSIsExpected(t *testing.T) {
	for name, at := range map[string]struct {
		stream
		visual bool
	}{
		"three ahead":                {stream{ahead: 3}, false},
		"two ahead":                  {stream{ahead: 2}, true},
		"two, and more beside":       {stream{ahead: 2, beside: 4}, true},
		"three ahead, on one runway": {stream{ahead: 3, alone: true}, true},
	} {
		_, said := at.calls(t)
		if at.visual {
			assert.Contains(t, said, "Expect visual approach runway zero eight right", name)
			assert.Contains(t, said, "in sight", name)
		} else {
			assert.Contains(t, said, "Expect ILS runway zero eight right approach", name)
			assert.NotContains(t, said, "in sight", name)
		}
	}
}

// What an arrival was told stands while those ahead become more or fewer.
func TestWhatIsExpectedDoesNotChangeWithTheStream(t *testing.T) {
	three, two := stream{ahead: 3}, stream{ahead: 2}
	ask := judgementStub{Intent: "approach_request", Confidence: 0.95}

	h, _ := three.calls(t, ask)
	assert.Contains(t, pilotSaysAt(t, h, two.world(), "request vectors"), "ILS runway zero eight right")
	assert.True(t, approachState(t, h).Briefed.Instrument)

	h, _ = two.calls(t, ask)
	assert.Contains(t, pilotSaysAt(t, h, three.world(), "request vectors"), "visual approach runway zero eight right")
}

// On vectors behind a stream nobody is asked to look for the field, and a pilot who
// reports it is still cleared for the visual.
func TestThePilotStillGetsTheVisualBehindAStream(t *testing.T) {
	three := stream{ahead: 3}
	h, _ := three.calls(t, judgementStub{Intent: "field_in_sight", Confidence: 0.95})
	assert.Contains(t, pilotSaysAt(t, h, three.world(), "field in sight"), "cleared visual approach runway zero eight right")

	h, _ = three.calls(t, judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "visual"}})
	assert.Contains(t, pilotSaysAt(t, h, three.world(), "request the visual"), "visual approach runway zero eight right")
	require.NotNil(t, approachState(t, h).Briefed)
	assert.Equal(t, approach.ApproachBriefed{Runway: "08R"}, *approachState(t, h).Briefed)
}
