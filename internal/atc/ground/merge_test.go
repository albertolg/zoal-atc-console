package ground_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// mergeStop is one aircraft standing at a junction: the places of its route up to
// the junction, and where it stands.
type mergeStop struct {
	id      string
	entry   []string
	at      geo.Point
	heading float64
}

// mergeCase is two aircraft giving way to each other at one junction. first is
// the one Ground is to send first, and onward the route both leave by, from the
// junction to the hold short.
type mergeCase struct {
	field, runway string
	points        map[string]geo.Point
	first, second mergeStop
	onward        []string
	// standBy is a stop Ground may not sort out: both hear "stand by".
	standBy bool
}

// These are the two recorded stops at n669 at Fiumicino. Both original taxis
// had an anonymous give-way point. Fly on from them without issuing a new route.
func TestTwoPilotsReportTheLIRFMergeAndGroundSendsThemInOrder(t *testing.T) {
	reportTheMerge(t, mergeCase{field: "LIRF", runway: "34L",
		points: map[string]geo.Point{
			"n668": geo.At(41.792412, 12.239341), "n429": geo.At(41.789483, 12.242361), "n669": geo.At(41.789259, 12.24062),
			"j111": geo.At(41.787765187480474, 12.241263007522766), "n650": geo.At(41.783583, 12.24301),
		},
		first:  mergeStop{"IBE0654", []string{"n668"}, geo.At(41.78972610583849, 12.240430531948618), 163.1727},
		second: mergeStop{"RYR51HG", []string{"n429"}, geo.At(41.78934192972193, 12.241264350293932), 260.2027},
		onward: []string{"n669", "j111", "n650"},
	})
}

// The two recorded stops at n263 at O'Hare, where they stood 88 minutes. The
// last segment of AAL2419's way in is 21 metres long, and it stands on the one
// before. The route is cut short at n218, on the way to 27L.
func TestAnAircraftStoppedBeforeAShortLastSegmentIsAtTheMerge(t *testing.T) {
	reportTheMerge(t, kordMerge())
}

// Measured along the route, a stop still has to be on it, near the junction and
// clear of the other aircraft's way.
func TestAStopOffTheRouteOrInTheOthersWayIsNotSortedOut(t *testing.T) {
	for name, change := range map[string]func(c *mergeCase){
		"in the way before the last segment": func(c *mergeCase) {
			// 55 metres from the last segment, 36 from the one the other is on.
			c.points["n265"] = geo.At(41.9774, -87.8965)
			c.first.at = geo.At(41.9775, -87.8959)
		},
		"beside the route": func(c *mergeCase) { c.second.at = geo.At(41.978120, -87.895640) },
		"the long way round to the junction": func(c *mergeCase) {
			// 58 metres from the junction, and over 100 by its route.
			c.points["n262"] = geo.At(41.978080, -87.895234)
			c.points["n803"] = geo.At(41.978080, -87.895902)
			c.points["j178"] = geo.At(41.977700, -87.895902)
			c.second.at = geo.At(41.977750, -87.895902)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := kordMerge()
			change(&c)
			c.standBy = true
			reportTheMerge(t, c)
		})
	}
}

func kordMerge() mergeCase {
	return mergeCase{field: "KORD", runway: "27L",
		points: map[string]geo.Point{
			"n60": geo.At(41.977839, -87.897543), "j178": geo.At(41.977832188520075, -87.89668318164951),
			"n803": geo.At(41.977826, -87.895902), "n262": geo.At(41.977822, -87.895238),
			"n266": geo.At(41.975134, -87.895249), "n264": geo.At(41.975856, -87.895245), "n265": geo.At(41.976754, -87.895241),
			"n263": geo.At(41.977635, -87.895234), "n316": geo.At(41.977639, -87.894332), "n311": geo.At(41.97861, -87.894329),
			"n310": geo.At(41.97894, -87.894207), "n308": geo.At(41.979245, -87.893919), "n309": geo.At(41.980242, -87.892308),
			"n307": geo.At(41.980908, -87.891243), "n218": geo.At(41.981229, -87.890719),
		},
		first:  mergeStop{"AAL947", []string{"n266", "n264", "n265"}, geo.At(41.977143, -87.895238), 0.3},
		second: mergeStop{"AAL2419", []string{"n60", "j178", "n803", "n262"}, geo.At(41.977826, -87.895831), 90.5},
		onward: []string{"n263", "n316", "n311", "n310", "n308", "n309", "n307", "n218"},
	}
}

// reportTheMerge has both pilots report the stop, and Ground send them on one
// after the other.
func reportTheMerge(t *testing.T, c mergeCase) {
	ctx := t.Context()
	points, last := c.points, c.onward[len(c.onward)-1]
	join, end := points[c.onward[0]], points[last]
	surface := contract.Surface{AirportID: c.field}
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
	start := func(stop mergeStop) *pilot {
		id := stop.id
		f := motion.Parked(stop.at, stop.heading, 14, motion.Performance{})
		path := slices.Concat(stop.entry, c.onward)
		var route []geo.Point
		for _, name := range path {
			route = append(route, points[name])
		}
		f.Taxi(route, []geo.Point{end})
		f.GiveWay(join)
		var state ground.State
		require.NoError(t, json.Unmarshal(module.InitialState(), &state))
		state.Facility = c.field
		state.Taxi = &ground.TaxiInstruction{ID: id + "-taxi", Path: path, Destination: c.runway, DestinationNode: last, DestinationRunway: true, HoldShort: c.runway, Heard: true, ReadBack: true,
			Taxi: &contract.Element{Kind: contract.ElementTaxi, Route: route, GiveWayAt: &join}}
		raw, err := json.Marshal(state)
		require.NoError(t, err)
		for _, z := range contract.ZonesAlong(c.field, id, "taxi", scenarioNow.Add(time.Hour), path) {
			zones.give(z)
		}
		return &pilot{id: id, flight: f, turn: contract.Turn{State: raw, Input: contract.Input{Flight: contract.FlightView{ID: id, Callsign: id, ActiveFrequencyHz: 121900000}, Station: contract.StationView{Role: contract.RoleGround, Facility: c.field, FrequencyHz: 121900000}}}}
	}
	first, second := start(c.first), start(c.second)
	step := func() {
		a, b := first.flight.Neighbour(), second.flight.Neighbour()
		a.FlightID, b.FlightID = first.id, second.id
		// Two people: neither goes of its own accord, as simulated aircraft do.
		a.Piloted, b.Piloted = true, true
		first.flight.Traffic([]motion.Neighbour{b})
		second.flight.Traffic([]motion.Neighbour{a})
		first.flight.Advance(1)
		second.flight.Advance(1)
	}
	if !c.standBy {
		for range 35 {
			step()
		}
		require.True(t, first.flight.StoppedForTraffic())
		require.True(t, second.flight.StoppedForTraffic())
	}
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
			p.flight.Obey(out.Transmission.Elements, c.field, nil)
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
	picture(second, first)
	picture(first, second)
	for _, p := range []*pilot{second, first} {
		tx := act(p, "holding_for_traffic")
		require.NotNil(t, tx)
		if c.standBy {
			require.Empty(t, tx.Elements, tx.Text)
			continue
		}
		require.NotEmpty(t, tx.Elements, tx.Text)
		require.Equal(t, contract.ElementHoldPosition, tx.Elements[0].Kind)
	}
	if c.standBy {
		return
	}
	act(first, "readback")
	require.Nil(t, act(first, ""), "the other hold has not been read back")
	act(second, "readback")
	require.Nil(t, act(second, ""))
	traffic := first.turn.Input.World.Tracks[0]
	traffic.FlightID, traffic.ID = "third", "third-track"
	traffic.LatitudeDeg, traffic.LongitudeDeg = join.LatitudeDeg, join.LongitudeDeg
	first.turn.Input.World.Tracks = append(first.turn.Input.World.Tracks, traffic)
	require.Nil(t, act(first, ""), "occupied junction")
	picture(first, second)
	tx := act(first, "")
	require.NotNil(t, tx)
	require.Equal(t, second.id, tx.Elements[0].Passing)
	require.Contains(t, tx.Text, "hold short")
	for range 50 {
		step()
	}
	require.Greater(t, join.SurfaceMeters(first.flight.State.Position), 140.0)
	require.Zero(t, second.flight.State.GroundspeedKts)
	picture(second, first)
	require.Nil(t, act(second, ""), "one clear report does not end the hold")
	now = now.Add(12 * time.Second)
	picture(second, first)
	tx = act(second, "")
	require.NotNil(t, tx)
	require.Equal(t, contract.ElementContinueTaxi, tx.Elements[0].Kind)
	for range 130 {
		step()
	}
	require.Greater(t, join.SurfaceMeters(second.flight.State.Position), 400.0)
	require.Less(t, end.SurfaceMeters(first.flight.State.Position), 15.0)
	require.Zero(t, first.flight.State.GroundspeedKts, "still holding short")
}
