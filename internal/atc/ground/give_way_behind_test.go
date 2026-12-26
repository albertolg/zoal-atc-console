package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareEchoTwo is the way off 27C at O'Hare on Echo two. The places, names and
// identifiers are the global scenery's, less the stand.
func ohareEchoTwo() contract.Surface {
	taxi := func(id string, lat, lon float64) contract.SurfaceNode {
		return contract.SurfaceNode{ID: id, Kind: contract.SurfaceTaxiway, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	return contract.Surface{
		AirportID: "KORD",
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "9C", LatitudeDeg: 41.9883034, LongitudeDeg: -87.9315687},
			{Ident: "27C", LatitudeDeg: 41.9883095, LongitudeDeg: -87.8902418},
		}, WidthFt: 200}},
		Nodes: []contract.SurfaceNode{
			taxi("n756", 41.98796, -87.914592),
			{ID: "n391", Kind: contract.SurfaceRunwayHold, Runway: "27C", LatitudeDeg: 41.987474, LongitudeDeg: -87.915818},
			taxi("n390", 41.987223, -87.916377), taxi("n489", 41.986793, -87.916381), taxi("n487", 41.986792, -87.918239),
			{ID: "s58", Kind: contract.SurfaceParking, Name: "Gate 1", LatitudeDeg: 41.984716, LongitudeDeg: -87.91823},
		},
		Edges: []contract.SurfaceEdge{
			{From: "n756", To: "n391", Taxiway: "E2", OneWay: true}, {From: "n391", To: "n390", Taxiway: "E2", OneWay: true},
			{From: "n390", To: "n489", Taxiway: "E2", OneWay: true}, {From: "n489", To: "n487", Taxiway: "E"},
			{From: "n487", To: "s58"},
		},
	}
}

// At a simulated O'Hare UAL2465 landed behind SKW4991 and stopped with its tail
// over the edge of 27C, because SKW4991 was on the way off in front of it. Ground
// told SKW4991 to hold for UAL2465, so neither could move and the runway was shut
// for the 86 minutes left. An aircraft behind is not one to give way to. One
// standing in front, even just in front, still is.
func TestAnArrivalDoesNotGiveWayToTheAircraftBehindIt(t *testing.T) {
	const offTheRunway, backAtIt = 241.9, 61.9
	for name, there := range map[string]struct {
		lat, lon, facing float64
		held             bool
	}{
		"UAL2465, behind on the way off":     {41.988031, -87.914262, offTheRunway, false},
		"behind, but this one faces it":      {41.988031, -87.914262, backAtIt, true},
		"in front":                           {41.98760, -87.91550, offTheRunway, true},
		"just off the nose":                  {41.98772, -87.91519, offTheRunway, true},
		"in front, round the corner of Echo": {41.98700, -87.916379, offTheRunway, true},
	} {
		t.Run(name, func(t *testing.T) {
			h, err := scenario.New(ground.New(ground.Dependencies{
				Model: judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}),
				Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
					return ohareEchoTwo(), true, nil
				}),
				Zones: newAuthority(),
			}))
			require.NoError(t, err)
			h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel}).Tune(groundChannel)
			world := standingAt(41.987802, -87.914992)
			world.Ownship.HeadingDeg = there.facing
			require.Equal(t, "n756", issuedTaxi(t, h, world).Path[0])

			h.Advance(time.Minute)
			world.Tracks = []contract.Track{{
				ID: "participant:other", FlightID: "other", Callsign: "OTHER", AircraftType: "B738",
				Class: contract.TrackParticipant, Identification: contract.IdentificationReported,
				LatitudeDeg: there.lat, LongitudeDeg: there.lon, OnGround: true,
				ObservedAt: scenarioNow.Add(time.Minute), Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise,
				Actor: contract.ActorAircraft, Motion: contract.MotionStopped,
			}}
			report(t, h, world)
			assert.Equal(t, there.held, groundState(t, h).RampHeld != "")
		})
	}
}
