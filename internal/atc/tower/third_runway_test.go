package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// milwaukee is the north end of General Mitchell as X-Plane draws it. The way up
// Golf and Echo to 19R goes over 31 and then over 25R. The 19R line on Victor lies
// between the two, 382 metres down the runway.
func milwaukee() contract.Surface {
	runway := func(a string, aLat, aLon float64, b string, bLat, bLon float64) contract.Runway {
		return contract.Runway{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: a, LatitudeDeg: aLat, LongitudeDeg: aLon}, {Ident: b, LatitudeDeg: bLat, LongitudeDeg: bLon},
		}}
	}
	line := func(id, runway string, latitude, longitude float64) contract.SurfaceNode {
		return contract.SurfaceNode{
			ID: id, Kind: contract.SurfaceRunwayHold, Runway: runway, LatitudeDeg: latitude, LongitudeDeg: longitude,
		}
	}
	return contract.Surface{AirportID: "KMKE", Name: "General Mitchell Intl",
		Runways: []contract.Runway{
			runway("1L", 42.9305072, -87.8976518, "19R", 42.9576999, -87.8929986),
			runway("13", 42.958159, -87.90344, "31", 42.947925, -87.8881175),
			runway("7L", 42.9527486, -87.9053523, "25R", 42.9569027, -87.8883029),
		},
		Nodes: []contract.SurfaceNode{
			line("n308", "31", 42.952486, -87.8964), line("n307", "13", 42.953778, -87.895504),
			line("n303", "19R", 42.954467, -87.894601),
			line("n333", "25R", 42.954702, -87.895018), line("n334", "25R", 42.955883, -87.894816),
			line("n339", "19R", 42.957431, -87.894141), line("n342", "19R", 42.957507, -87.891966),
		},
	}
}

func onEcho(latitude, longitude, knots float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: latitude, LongitudeDeg: longitude, HeadingDeg: 7.2, GroundspeedKts: knots, OnGround: true,
	}}
}

func towerAt(t *testing.T, surface contract.Surface) *scenario.Harness {
	t.Helper()
	return working(t, surface.AirportID, surface.AirportID+"_TWR", tower.Dependencies{
		Model: judging("contact", 0.95, nil),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
		Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 190, SpeedKts: 7}),
	})
}

// SKW5402 was kept to depart 19R once over 31, with 25R still to cross. It stopped at
// the 25R line, and nobody cleared it over for the rest of the flight.
func TestACrossingWithAnotherRunwayStillToCrossGoesBackToGround(t *testing.T) {
	h := towerAt(t, milwaukee())
	_, err := h.Coordination(context.Background(), lentToCross("31", "19R"))
	require.NoError(t, err)
	crossed := checksIn(t, h.World(onEcho(42.952436, -87.896435, 0)))
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway three one.", crossed.Transmission.Text)

	_, err = h.World(onEcho(42.953162, -87.89593, 15)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	over, err := h.World(onEcho(42.954025, -87.895319, 15)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, over.Transmission)
	assert.Contains(t, over.Transmission.Text, "contact Ground")
	assert.Empty(t, towerState(t, h).ExpectedRunway, "not a departure yet")

	// Ground lends it again for the last runway on the way.
	_, err = h.Coordination(context.Background(), lentToCross("25R", "19R"))
	require.NoError(t, err)
	last := checksIn(t, h.World(onEcho(42.954648, -87.895028, 0)))
	require.NotNil(t, last.Transmission)
	assert.Equal(t, "TEST123, cross runway two five right, hold short of runway one niner right.", last.Transmission.Text)
	_, err = h.World(onEcho(42.955293, -87.89492, 15)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, err = h.World(onEcho(42.957256, -87.894574, 15)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "19R", towerState(t, h).ExpectedRunway)
	ready, err := h.World(onEcho(42.957431, -87.894141, 0)).Press(context.Background(), "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, ready.Transmission)
	assert.Contains(t, ready.Transmission.Text, "cleared for takeoff")
}

// The next parallel along is no nearer for that where a third runway lies between,
// and a field that draws no hold lines is judged by where the runway begins.
func TestACrossingToAParallelBeyondAThirdRunwayGoesBackToGround(t *testing.T) {
	field := closeParallels()
	middle := contract.Runway{WidthFt: 150}
	for i, end := range field.Runways[0].Ends {
		end.Ident = []string{"15C", "33C"}[i]
		end.LatitudeDeg += 0.0013
		end.LongitudeDeg += 0.00145
		middle.Ends = append(middle.Ends, end)
	}
	field.Runways = append(field.Runways, middle)
	h := towerAt(t, field)
	_, err := h.Coordination(context.Background(), lentToCross("33L", "33R"))
	require.NoError(t, err)
	crossed := checksIn(t, h.World(across(-120)))
	require.NotNil(t, crossed.Transmission)
	assert.Equal(t, "TEST123, cross runway three three left.", crossed.Transmission.Text)
}

// lentSaying is lentToCross with Ground saying whether another crossing follows.
func lentSaying(t *testing.T, runway, destination string, another bool) contract.CoordinationEvent {
	t.Helper()
	lent := lentToCross(runway, destination)
	payload, err := json.Marshal(map[string]any{
		"runway": runway, "callsign": "TEST123", "purpose": "crossing", "destination": destination,
		"anotherCrossing": another,
	})
	require.NoError(t, err)
	lent.Payload = payload
	return lent
}

// Ground knows the route, so its word is taken over the diagram, either way: a taxi can
// bend over a third runway that is not on the straight way, or go round one that is.
func TestGroundSaysWhetherAnotherCrossingFollows(t *testing.T) {
	for name, test := range map[string]struct {
		runway  string
		from    contract.WorldView
		another bool
		said    string
	}{
		"one that the straight way misses": {"25R", onEcho(42.954648, -87.895028, 0), true,
			"TEST123, cross runway two five right."},
		"none, though the straight way has one": {"31", onEcho(42.952436, -87.896435, 0), false,
			"TEST123, cross runway three one, hold short of runway one niner right."},
	} {
		t.Run(name, func(t *testing.T) {
			h := towerAt(t, milwaukee())
			_, err := h.Coordination(t.Context(), lentSaying(t, test.runway, "19R", test.another))
			require.NoError(t, err)
			crossed := checksIn(t, h.World(test.from))
			require.NotNil(t, crossed.Transmission)
			assert.Equal(t, test.said, crossed.Transmission.Text)
		})
	}
}
