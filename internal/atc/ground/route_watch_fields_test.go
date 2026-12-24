package ground_test

import (
	"context"
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The watch over real airports: every taxi driven as it was given hears
// nothing about its route, and a wrong turn made anywhere on one is answered.
//
// Not crying wolf alone is a watch that could be switched off and pass, so
// both are measured. The fields are the diagrams this package keeps, which are
// X-Plane's own as the console builds them. On 17 December, with 150 taxis
// tried at each, 430 driven as given heard nothing and all 231 wrong turns onto
// named taxiways were answered; forty keeps the gate quick.
func TestRouteWatchOverRealDiagrams(t *testing.T) {
	for _, icao := range []string{"cyow", "cywg", "ksan"} {
		t.Run(strings.ToUpper(icao), func(t *testing.T) {
			t.Parallel()
			body, err := os.ReadFile("testdata/" + icao + "_surface.json")
			require.NoError(t, err)
			var surface contract.Surface
			require.NoError(t, json.Unmarshal(body, &surface))
			field := newRealField(surface)
			random := rand.New(rand.NewPCG(92, 1217))

			taxis, turns, answered, guarded, followed, quiet := 0, 0, 0, 0, 0, 0
			for range 40 {
				d, ok := field.taxi(t, random)
				if !ok {
					continue
				}
				path := field.toTheHold(d.state().Taxi)
				if field.length(path) < 300 {
					continue
				}
				taxis++
				for _, leg := range field.legs(path) {
					d.along(leg[0], leg[1], func(said string) {
						assert.NotContains(t, said, "off your route", "%v", path)
						assert.NotContains(t, said, "the wrong way", "%v", path)
					})
					if d.state().Taxi == nil {
						break
					}
					require.Empty(t, d.state().RouteWatch.Runway, "stopped on the way it was sent: %v", path)
				}

				wrong, named := field.wrongTurn(random, path)
				if wrong == nil {
					continue
				}
				w, ok := field.taxiAgain(t, d)
				if !ok {
					continue
				}
				if !named {
					continue
				}
				turns++
				heard, adopted := "", false
				before := strings.Join(w.state().Taxi.Path, " ")
				for _, leg := range field.legs(append(field.upTo(path, wrong[0]), wrong[1:]...)) {
					w.along(leg[0], leg[1], func(said string) {
						if heard == "" {
							heard = said
						}
					})
					if taxi := w.state().Taxi; taxi != nil && heard == "" && strings.Join(taxi.Path, " ") != before {
						adopted = true
					}
				}
				switch {
				case strings.Contains(heard, "route"), strings.Contains(heard, "unable"):
					answered++
				case heard != "":
					guarded++
				case adopted:
					followed++
				default:
					quiet++
				}
			}
			t.Logf("%d taxis as given; %d wrong turns: %d given a new route, %d stopped for a runway, %d still on the words, %d not seen",
				taxis, turns, answered, guarded, followed, quiet)
			require.Greater(t, taxis, 25)
			require.GreaterOrEqual(t, turns, 8)
			assert.LessOrEqual(t, float64(quiet)/float64(turns), 0.05, "wrong turns nobody saw")
		})
	}
}

// realField is a diagram to drive on.
type realField struct {
	surface contract.Surface
	nodes   map[string]contract.SurfaceNode
	edges   map[string][]contract.SurfaceEdge
	stands  []contract.SurfaceNode
}

func newRealField(surface contract.Surface) realField {
	f := realField{surface: surface, nodes: map[string]contract.SurfaceNode{}, edges: map[string][]contract.SurfaceEdge{}}
	for _, node := range surface.Nodes {
		f.nodes[node.ID] = node
		if node.Kind == contract.SurfaceParking {
			f.stands = append(f.stands, node)
		}
	}
	for _, edge := range surface.Edges {
		f.edges[edge.From] = append(f.edges[edge.From], edge)
		if !edge.OneWay {
			f.edges[edge.To] = append(f.edges[edge.To], contract.SurfaceEdge{
				From: edge.To, To: edge.From, Taxiway: edge.Taxiway, OnRunway: edge.OnRunway})
		}
	}
	return f
}

// realDrive is an aircraft on a real field.
type realDrive struct {
	*scenario.Harness
	t           *testing.T
	stand       contract.SurfaceNode
	destination string
}

func (d *realDrive) state() ground.State { return groundState(d.t, d.Harness) }

// taxi is an aircraft at some stand cleared to some runway.
func (f *realField) taxi(t *testing.T, random *rand.Rand) (realDrive, bool) {
	runway := f.surface.Runways[random.IntN(len(f.surface.Runways))]
	return f.cleared(t, f.stands[random.IntN(len(f.stands))], "runway "+runway.Ends[random.IntN(2)].Ident)
}

func (f *realField) taxiAgain(t *testing.T, d realDrive) (realDrive, bool) {
	return f.cleared(t, d.stand, d.destination)
}

func (f *realField) cleared(t *testing.T, stand contract.SurfaceNode, destination string) (realDrive, bool) {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": destination}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return f.surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "REAL_GND", Facility: f.surface.AirportID, FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	d := realDrive{h, t, stand, destination}
	d.at(stand.Position(), 0, 0)
	_, err = h.Pilot(t.Context(), "taxi to "+destination)
	require.NoError(t, err)
	require.NoError(t, h.Played(t.Context()))
	return d, d.state().Taxi != nil
}

func (d *realDrive) at(where geo.Point, heading, knots float64) {
	d.World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: where.LatitudeDeg, LongitudeDeg: where.LongitudeDeg,
		HeadingDeg: heading, GroundspeedKts: knots, OnGround: true,
	}})
}

// along drives one leg at fifteen knots, telling hear about what is said.
func (d *realDrive) along(from, to geo.Point, hear func(string)) {
	d.t.Helper()
	length := from.SurfaceMeters(to)
	for gone := 0.0; gone < length; gone += 15.4 {
		share := gone / length
		d.at(geo.At(from.LatitudeDeg+(to.LatitudeDeg-from.LatitudeDeg)*share,
			from.LongitudeDeg+(to.LongitudeDeg-from.LongitudeDeg)*share), from.BearingTo(to), 15)
		d.Advance(2 * time.Second)
		result, err := d.WorldChanged(d.t.Context(), contract.WorldPositionReport, "")
		require.NoError(d.t, err)
		if result.Transmission != nil {
			hear(result.Transmission.Text)
			require.NoError(d.t, d.Played(d.t.Context()))
		}
	}
}

// toTheHold is the route as far as it is cleared.
func (f *realField) toTheHold(taxi *ground.TaxiInstruction) []string {
	hold, _ := f.surface.FindRunway(taxi.HoldShort)
	for i, id := range taxi.Path {
		if node := f.nodes[id]; i > 0 && node.Kind == contract.SurfaceRunwayHold && hold.Designates(node.Runway) {
			return taxi.Path[:i+1]
		}
	}
	return taxi.Path
}

func (f *realField) legs(path []string) [][2]geo.Point {
	var legs [][2]geo.Point
	for i := 0; i+1 < len(path); i++ {
		from, to := f.nodes[path[i]], f.nodes[path[i+1]]
		legs = append(legs, [2]geo.Point{from.Position(), to.Position()})
	}
	return legs
}

func (f *realField) length(path []string) float64 {
	total := 0.0
	for _, leg := range f.legs(path) {
		total += leg[0].SurfaceMeters(leg[1])
	}
	return total
}

func (f *realField) upTo(path []string, id string) []string {
	for i, node := range path {
		if node == id {
			return append([]string{}, path[:i+1]...)
		}
	}
	return nil
}

// wrongTurn is a way off the route at one of its junctions, taken as straight
// as it goes for four hundred metres. Named is that it spends a hundred of them
// on taxiways with names, clear of the route: where it does not, nothing is
// meant to be said.
func (f *realField) wrongTurn(random *rand.Rand, path []string) (wrong []string, named bool) {
	onRoute := map[string]bool{}
	for i := 0; i+1 < len(path); i++ {
		onRoute[path[i]+">"+path[i+1]], onRoute[path[i+1]+">"+path[i]] = true, true
	}
	var turns []contract.SurfaceEdge
	for i := 1; i+1 < len(path); i++ {
		from, to := f.nodes[path[i-1]], f.nodes[path[i]]
		fromPosition := from.Position()
		heading := fromPosition.BearingTo(to.Position())
		for _, edge := range f.edges[path[i]] {
			if !onRoute[edge.From+">"+edge.To] && !edge.OnRunway && f.turn(heading, edge) <= 100 {
				turns = append(turns, edge)
			}
		}
	}
	if len(turns) == 0 {
		return nil, false
	}
	edge := turns[random.IntN(len(turns))]
	wrong = []string{edge.From, edge.To}
	gone, onNamed := 0.0, 0.0
	for {
		fromNode, toNode := f.nodes[edge.From], f.nodes[edge.To]
		from, to := fromNode.Position(), toNode.Position()
		length := from.SurfaceMeters(to)
		gone += length
		if strings.TrimSpace(edge.Taxiway) != "" {
			for along := 0.0; along < length; along += 10 {
				share := along / length
				at := geo.At(from.LatitudeDeg+(to.LatitudeDeg-from.LatitudeDeg)*share,
					from.LongitudeDeg+(to.LongitudeDeg-from.LongitudeDeg)*share)
				if f.fromRoute(path, at) > 35 {
					onNamed += 10
				}
			}
		}
		if gone > 400 {
			break
		}
		best, sharpest := contract.SurfaceEdge{}, 100.0
		for _, next := range f.edges[edge.To] {
			if next.To == edge.From || next.OnRunway || onRoute[next.From+">"+next.To] {
				continue
			}
			if turn := f.turn(from.BearingTo(to), next); turn < sharpest {
				best, sharpest = next, turn
			}
		}
		if best.To == "" {
			break
		}
		edge = best
		wrong = append(wrong, edge.To)
	}
	return wrong, onNamed >= 100
}

// fromRoute is how far a place is from the route, sampled along it.
func (f *realField) fromRoute(path []string, at geo.Point) float64 {
	nearest := math.Inf(1)
	for _, leg := range f.legs(path) {
		for share := 0.0; share <= 1; share += 0.05 {
			nearest = math.Min(nearest, at.SurfaceMeters(geo.At(
				leg[0].LatitudeDeg+(leg[1].LatitudeDeg-leg[0].LatitudeDeg)*share,
				leg[0].LongitudeDeg+(leg[1].LongitudeDeg-leg[0].LongitudeDeg)*share)))
		}
	}
	return nearest
}

func (f *realField) turn(heading float64, edge contract.SurfaceEdge) float64 {
	from, to := f.nodes[edge.From], f.nodes[edge.To]
	fromPosition := from.Position()
	off := math.Abs(math.Mod(fromPosition.BearingTo(to.Position())-heading+540, 360) - 180)
	return off
}
