package ground_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// These are the two recorded stops at n669 at Fiumicino. Both original taxis
// had an anonymous give-way point. Fly on from them without issuing a new route.
func TestTwoPilotsReportTheLIRFMergeAndGroundSendsThemInOrder(t *testing.T) {
	ctx := t.Context()
	north := geo.At(41.792412, 12.239341)
	east := geo.At(41.789483, 12.242361)
	join := geo.At(41.789259, 12.24062)
	exit := geo.At(41.787765187480474, 12.241263007522766)
	end := geo.At(41.783583, 12.24301)
	points := map[string]geo.Point{"n668": north, "n429": east, "n669": join, "j111": exit, "n650": end}
	surface := contract.Surface{AirportID: "LIRF"}
	for name, at := range points {
		surface.Nodes = append(surface.Nodes, contract.SurfaceNode{ID: name, Kind: contract.SurfaceTaxiway, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg})
	}
	zones := newAuthority()
	module := ground.New(ground.Dependencies{Zones: zones, Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil })})
	type pilot struct {
		id     string
		flight *motion.Flight
		turn   contract.Turn
	}
	start := func(id, entry string, pos geo.Point, heading float64) *pilot {
		f := motion.Parked(pos, heading, 14, motion.Performance{})
		path := []string{entry, "n669", "j111", "n650"}
		route := []geo.Point{points[entry], join, exit, end}
		f.Taxi(route, []geo.Point{end})
		f.GiveWay(join)
		var state ground.State
		require.NoError(t, json.Unmarshal(module.InitialState(), &state))
		state.Facility = "LIRF"
		state.Taxi = &ground.TaxiInstruction{ID: id + "-taxi", Path: path, Destination: "34L", DestinationNode: "n650", DestinationRunway: true, HoldShort: "34L", Heard: true, ReadBack: true,
			Taxi: &contract.Element{Kind: contract.ElementTaxi, Route: route, GiveWayAt: &join}}
		raw, err := json.Marshal(state)
		require.NoError(t, err)
		z := contract.Intersection("LIRF", id, entry, "n669", "j111")
		z.Purpose = "taxi"
		zones.give(z)
		return &pilot{id: id, flight: f, turn: contract.Turn{State: raw, Input: contract.Input{Flight: contract.FlightView{ID: id, Callsign: id, ActiveFrequencyHz: 121900000}, Station: contract.StationView{Role: contract.RoleGround, Facility: "LIRF", FrequencyHz: 121900000}}}}
	}
	ibe := start("IBE0654", "n668", geo.At(41.78972610583849, 12.240430531948618), 163.1727)
	ryr := start("RYR51HG", "n429", geo.At(41.78934192972193, 12.241264350293932), 260.2027)
	step := func() {
		a, b := ibe.flight.Neighbour(), ryr.flight.Neighbour()
		a.FlightID, b.FlightID = ibe.id, ryr.id
		ibe.flight.Traffic([]motion.Neighbour{b})
		ryr.flight.Traffic([]motion.Neighbour{a})
		ibe.flight.Advance(1)
		ryr.flight.Advance(1)
	}
	for range 35 {
		step()
	}
	require.True(t, ibe.flight.StoppedForTraffic())
	require.True(t, ryr.flight.StoppedForTraffic())
	now := scenarioNow
	picture := func(p, peer *pilot) {
		s := p.flight.State
		at := peer.flight.State.Position
		p.turn.Input.World = contract.WorldView{Ownship: contract.AircraftState{OnGround: true, LatitudeDeg: s.Position.LatitudeDeg, LongitudeDeg: s.Position.LongitudeDeg, HeadingDeg: s.HeadingDeg, GroundspeedKts: s.GroundspeedKts},
			Tracks: []contract.Track{{ID: "track-" + peer.id, FlightID: peer.id, Callsign: peer.id, OnGround: true, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, ObservedAt: now, Identification: contract.IdentificationReported, Motion: contract.MotionStopped}}}
	}
	act := func(p *pilot, key string) *contract.Transmission {
		p.turn.Input.EventID = fmt.Sprintf("%s-%d", p.id, p.turn.StateVersion)
		p.turn.Input.ReceivedAt = now
		if key == "" {
			p.turn.Input.Kind, p.turn.Input.Transcript, p.turn.Input.WorldEvent = contract.InputWorldChanged, nil, &contract.WorldEvent{}
		} else {
			menu, err := module.Menu(ctx, p.turn)
			require.NoError(t, err)
			if key == "readback" {
				require.True(t, menu.Items[0].Readback)
				key = menu.Items[0].Key
			}
			item, found := menu.Offered(key)
			require.True(t, found)
			p.turn.Input.Kind, p.turn.Input.WorldEvent = contract.InputPilotTranscript, nil
			p.turn.Input.Transcript = &contract.Transcript{Text: item.Sentence, Typed: true, Confidence: 1, Selection: &contract.Selection{Key: key}}
		}
		out, err := module.Handle(ctx, p.turn)
		require.NoError(t, err)
		p.turn.State, err = module.Reduce(p.turn.State, out.Events)
		require.NoError(t, err)
		p.turn.StateVersion++
		if out.Transmission != nil {
			p.flight.Obey(out.Transmission.Elements, "LIRF", nil)
			delivered := p.turn
			delivered.Input.Kind, delivered.Input.WorldEvent, delivered.Input.Transcript = contract.InputDeliveryResult, nil, nil
			delivered.Input.Delivery = &contract.DeliveryResult{TransmissionID: out.Transmission.ID, Delivered: true}
			heard, err := module.Handle(ctx, delivered)
			require.NoError(t, err)
			p.turn.State, err = module.Reduce(p.turn.State, heard.Events)
			require.NoError(t, err)
		}
		return out.Transmission
	}
	picture(ryr, ibe)
	picture(ibe, ryr)
	for _, p := range []*pilot{ryr, ibe} {
		tx := act(p, "holding_for_traffic")
		require.NotNil(t, tx)
		require.NotEmpty(t, tx.Elements, tx.Text)
		require.Equal(t, contract.ElementHoldPosition, tx.Elements[0].Kind)
	}
	act(ibe, "readback")
	require.Nil(t, act(ibe, ""), "the other hold has not been read back")
	act(ryr, "readback")
	require.Nil(t, act(ryr, ""))
	traffic := ibe.turn.Input.World.Tracks[0]
	traffic.FlightID, traffic.ID = "third", "third-track"
	traffic.LatitudeDeg, traffic.LongitudeDeg = join.LatitudeDeg, join.LongitudeDeg
	ibe.turn.Input.World.Tracks = append(ibe.turn.Input.World.Tracks, traffic)
	require.Nil(t, act(ibe, ""), "occupied junction")
	picture(ibe, ryr)
	tx := act(ibe, "")
	require.NotNil(t, tx)
	require.Equal(t, ryr.id, tx.Elements[0].Passing)
	require.Contains(t, tx.Text, "hold short")
	for range 40 {
		step()
	}
	require.Greater(t, join.SurfaceMeters(ibe.flight.State.Position), 140.0)
	require.Zero(t, ryr.flight.State.GroundspeedKts)
	picture(ryr, ibe)
	require.Nil(t, act(ryr, ""), "one clear report does not end the hold")
	now = now.Add(12 * time.Second)
	picture(ryr, ibe)
	tx = act(ryr, "")
	require.NotNil(t, tx)
	require.Equal(t, contract.ElementContinueTaxi, tx.Elements[0].Kind)
	for range 130 {
		step()
	}
	require.Greater(t, join.SurfaceMeters(ryr.flight.State.Position), 400.0)
	require.Less(t, end.SurfaceMeters(ibe.flight.State.Position), 15.0)
	require.Zero(t, ibe.flight.State.GroundspeedKts, "still holding short")
}
