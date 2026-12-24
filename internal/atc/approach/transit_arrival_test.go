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

// A77: on 30 November MML101, inbound to Tenerife South, checked in with Gran
// Canaria Approach at FL336, fifty miles out, under a terminal area atc.dat
// files to FL460 over both fields. It was worked as passing through, told to
// climb to its filed FL350, and had nobody to be handed to: the sky to the
// runway was all Gran Canaria's.
//
// Here the neighbouring field sits forty-five miles north of Ottawa under Ottawa's
// sky, which reaches flight level four six zero.
var neighbour = contract.Airport{ICAO: "CYND", Name: "NEIGHBOUR", LatitudeDeg: cyow.LatitudeDeg + 45.0/60, LongitudeDeg: cyow.LongitudeDeg}

const neighbourApproach = 127700000

func inboundToTheNeighbour(t *testing.T) (*scenario.Harness, contract.WorldView) {
	t.Helper()
	board := filedHigh()
	board.strip.DestinationICAO = "CYND"
	board.strip.AltitudeFt = 34000
	airspace, jurisdictions := ceilingAt(46000)
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil),
		Airports: contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
			if strings.EqualFold(icao, "CYND") {
				return neighbour, true, nil
			}
			return airports().Airport(ctx, icao)
		}),
		Stations: contract.StationsFunc(func(ctx context.Context, icao string) ([]contract.StationView, error) {
			if strings.EqualFold(icao, "CYND") {
				return []contract.StationView{{ID: "CYND_APP", Facility: "CYND", Name: "NEIGHBOUR APPROACH", Role: contract.RoleApproach, FrequencyHz: neighbourApproach}}, nil
			}
			return stations().At(ctx, icao)
		}),
		Weather: vfr(), Strips: board, Airspace: airspace, Jurisdictions: jurisdictions,
	})
	h.World(out(5, 45, 34000))
	_, err := h.Pilot(context.Background(), "approach, test one two three with you, flight level three four zero")
	require.NoError(t, err)
	require.Equal(t, "CYOW", approachState(t, h).Transit)
	world := out(5, 45, 34000)
	world.Ownship.HeadingDeg = 0
	world.Ownship.GroundspeedKts = 400
	return h, world
}

// Inside the distance it needs to come down from its cruise, a transit is an
// arrival: it is not climbed toward that cruise, and inside the ring it is
// handed to its destination's own approach.
func TestATransitDescendingForANeighbourIsHandedToItsApproachNotClimbed(t *testing.T) {
	h, world := inboundToTheNeighbour(t)

	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "climb")
	}
	assert.Nil(t, approachState(t, h).Assigned)

	// Offered, accepted or unanswered, then transferred.
	for i := 0; i < 4 && (result.Transmission == nil || !strings.Contains(result.Transmission.Text, "contact")); i++ {
		result, err = h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Contains(t, result.Transmission.Text, "one two seven point seven")
}
