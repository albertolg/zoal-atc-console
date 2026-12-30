package ground_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareTaxi is Ground at the whole of O'Hare, landing and departing 27L, with one
// aircraft asking to taxi to 22L.
func ohareTaxi(t *testing.T, zones contract.SurfaceZones, callsign string) *scenario.Harness {
	t.Helper()
	return ohareTaxiNaming(t, zones, callsign, map[string]string{"destination": "runway 22L"})
}

// ohareTaxiNaming is ohareTaxi with what the pilot named. Departures are given 22L.
func ohareTaxiNaming(t *testing.T, zones contract.SurfaceZones, callsign string, named map[string]string) *scenario.Harness {
	t.Helper()
	surface := ohare(t)
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, named), Zones: zones,
		Field: &departing22L{},
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: callsign, Callsign: callsign})
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// departing22L is a field landing 27L that gives departures 22L.
type departing22L struct{}

func (*departing22L) InUse(_ context.Context, _ string, query contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	if query.Operation == contract.RunwayForField {
		return contract.RunwayInUse{Runway: "27L"}, true, nil
	}
	return contract.RunwayInUse{Runway: "22L"}, true, nil
}

// holding gives a flight the pavement along a path.
func holding(zones *authority, callsign, purpose string, path ...string) {
	for _, zone := range contract.ZonesAlong("KORD", callsign, purpose, time.Time{}, path) {
		zones.give(zone)
	}
}

// heldAt asks for the taxi and checks that it is held.
func heldAt(t *testing.T, h *scenario.Harness, world contract.WorldView) {
	t.Helper()
	held, err := h.World(world).Pilot(t.Context(), "Ground, request taxi")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
}

// At a simulated O'Hare UAL1094 stood on Golf for 22 minutes, because UAL441 and
// UAL723, and then others, held pieces of its route by Victor. A way by November was
// free and 314 metres longer. These are the positions at minute 40.
func TestATaxiHeldForReservedPavementIsSentRoundIt(t *testing.T) {
	zones := newAuthority()
	// Each push holds the junction it will face, whichever way it leaves it.
	holding(zones, "UAL441", "pushback", "s200", "j198", "n239")
	zones.give(contract.Intersection("KORD", "UAL441", "j198", "n239", ""))
	holding(zones, "UAL723", "pushback", "s206", "n695", "j207")
	zones.give(contract.Intersection("KORD", "UAL723", "n695", "j207", ""))
	h := ohareTaxi(t, zones, "UAL1094")
	world := standingAt(41.982887, -87.905919)
	world.Ownship.HeadingDeg = 90
	heldAt(t, h, world)

	h.Advance(30 * time.Second)
	early, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "the pavement may come free in a moment")

	h.Advance(90 * time.Second)
	round, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, round.Transmission)
	assert.Contains(t, round.Transmission.Text, "new route, taxi to runway two two left via Golf, Tango Tango, Bravo, Echo Echo, November")
	taxi := groundState(t, h).Taxi
	require.NotNil(t, taxi)
	assert.NotContains(t, taxi.Path, "j198")
	assert.NotContains(t, taxi.Path, "n695")
	assert.NotContains(t, taxi.Path, "n708", "not past the end of 28R and through the line its departures leave from")
	assert.Contains(t, zones.placesAt("KORD", "UAL1094"), "segment:n706|n707", "reserved by Yankee")

	// The usual way comes free. The aircraft keeps the one it has.
	require.NoError(t, zones.Release(t.Context(), "KORD", "UAL441"))
	require.NoError(t, zones.Release(t.Context(), "KORD", "UAL723"))
	h.Advance(time.Minute)
	after, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, after.Transmission)
	assert.Equal(t, taxi.Path, groundState(t, h).Taxi.Path)
}

// A pilot who asks to taxi and names no runway is given the one in use, and is sent
// round like any other. These are UAL1094's positions.
func TestATaxiHeldThatNamedNoRunwayIsSentRoundToo(t *testing.T) {
	zones := newAuthority()
	holding(zones, "UAL441", "pushback", "s200", "j198", "n239")
	zones.give(contract.Intersection("KORD", "UAL441", "j198", "n239", ""))
	h := ohareTaxiNaming(t, zones, "UAL1094", nil)
	world := standingAt(41.982887, -87.905919)
	world.Ownship.HeadingDeg = 90
	heldAt(t, h, world)
	h.Advance(2 * time.Minute)
	round, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, round.Transmission)
	assert.Contains(t, round.Transmission.Text, "new route, taxi to runway two two left via Golf")
}

// Pavement an aircraft waiting to cross has asked for again refuses a new route, and
// was not gone round: the same route was planned each time.
func TestATaxiHeldForAWayWantedIsSentRoundIt(t *testing.T) {
	zones := newAuthority()
	free := ohareTaxi(t, newAuthority(), "UAL1094")
	world := standingAt(41.982887, -87.905919)
	world.Ownship.HeadingDeg = 90
	_, err := free.World(world).Pilot(t.Context(), "Ground, request taxi")
	require.NoError(t, err)
	usual := groundState(t, free).Taxi
	require.NotNil(t, usual)
	require.Contains(t, usual.Path, "n239", "by Victor")
	at := slices.Index(usual.Path, "n239")
	mark := contract.Segment("KORD", "CROSSING", usual.Path[at+1], usual.Path[at])
	mark.Place = "wanted for a crossing " + mark.Place
	zones.give(mark)

	h := ohareTaxi(t, zones, "UAL1094")
	heldAt(t, h, world)
	h.Advance(2 * time.Minute)
	round, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, round.Transmission)
	assert.Contains(t, round.Transmission.Text, "new route, taxi to runway two two left")
}

// SKW5890 waited behind the stream to 27L at minute 128. The free way joined Bravo
// where AAL947 and AAL2419 stood waiting to do the same, both first. Behind them it
// would have waited again, so it is not sent there while they stand.
func TestATaxiIsNotSentRoundToWaitBehindAStandingAircraft(t *testing.T) {
	for _, test := range []struct {
		name   string
		motion contract.TrackMotion
		sent   bool
	}{
		{"standing", contract.MotionStopped, false},
		{"moving", contract.MotionMoving, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			zones := newAuthority()
			toBravo := []string{"n263", "n316", "n311", "n310", "n308", "n309", "n307", "n218", "n219", "n217", "n251", "n252"}
			holding(zones, "AAL947", "taxi", append([]string{"n266", "n264", "n265"}, toBravo...)...)
			holding(zones, "AAL2419", "taxi", append([]string{"j178", "n803", "n262"}, toBravo...)...)
			h := ohareTaxi(t, zones, "SKW5890")
			world := func(at time.Time) contract.WorldView {
				view := standingAt(41.982888, -87.903923)
				view.Ownship.HeadingDeg = 90
				for _, other := range []parked{{"AAL947", 41.977143, -87.895238, 0.3}, {"AAL2419", 41.977826, -87.895831, 90.5}} {
					view.Tracks = append(view.Tracks, contract.Track{
						ID: other.callsign, FlightID: other.callsign, Callsign: other.callsign, AircraftType: "B738",
						Class: contract.TrackParticipant, Actor: contract.ActorAircraft, Identification: contract.IdentificationReported,
						Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise, ObservedAt: at,
						LatitudeDeg: other.lat, LongitudeDeg: other.lon, GroundTrackDeg: other.faces, OnGround: true, Motion: test.motion,
					})
				}
				return view
			}
			heldAt(t, h, world(scenarioNow))
			h.Advance(2 * time.Minute)
			_, err := h.World(world(scenarioNow.Add(2*time.Minute))).WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			assert.Equal(t, test.sent, groundState(t, h).Taxi != nil)
		})
	}
}

// onEitherSideOfBravoSierra is two pushed onto Golf Romeo Echo Echo November at a simulated Denver,
// from either side of Bravo Sierra, each held for one in front, where they stood, and what each sees.
// Three minutes later both are due to be sent another way.
func onEitherSideOfBravoSierra(t *testing.T) (east, west *scenario.Harness, view func(string, time.Time) contract.WorldView) {
	t.Helper()
	zones, inUse := newAuthority(), "34L"
	at := map[string][3]float64{
		"SWA1562": {39.857299, -104.671001, 270.4}, "SKW4759": {39.857283, -104.669439, 270.7}, "SKW5608": {39.857122, -104.667797, 282.4},
	}
	view = func(callsign string, now time.Time) contract.WorldView {
		var tracks []contract.Track
		for _, other := range []string{"SWA1562", "SKW4759", "SKW5608"} {
			if other != callsign {
				track := stopped(other, at[other][0], at[other][1], now)
				track.Identification = contract.IdentificationReported
				tracks = append(tracks, track)
			}
		}
		return standing(at[callsign][0], at[callsign][1], at[callsign][2], tracks...)
	}
	east, west = denverFor(t, "SKW5608", "runway 34L", &inUse, zones), denverFor(t, "SKW4759", "runway 34L", &inUse, zones)
	heldAt(t, east, view("SKW5608", scenarioNow))
	heldAt(t, west, view("SKW4759", scenarioNow))
	east.Advance(3 * time.Minute)
	west.Advance(3 * time.Minute)
	return east, west, view
}

// The two were sent another way in the same second. Neither was told to give way, and they met at
// the junction and stood there for the rest of the run. A way round is given its order at a
// junction as a first route is.
func TestATaxiSentRoundIsToldToGiveWayWhereItJoinsAnother(t *testing.T) {
	east, west, view := onEitherSideOfBravoSierra(t)
	first := tick(t, east, view("SKW5608", scenarioNow.Add(3*time.Minute)))
	require.NotNil(t, first.Transmission)
	assert.NotContains(t, first.Transmission.Text, "give way")
	second := tick(t, west, view("SKW4759", scenarioNow.Add(3*time.Minute)))
	require.NotNil(t, second.Transmission)
	assert.Contains(t, second.Transmission.Text, "traffic ahead, new route, taxi to runway three four left via Golf Romeo Echo Echo November, Bravo Sierra")
	assert.Contains(t, second.Transmission.Text, "give way to the B738")
}
