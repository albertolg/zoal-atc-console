package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// offTheExit is where twenty arrivals off 08L at Miami stood at their first call to Ground:
// at the end of the exit, 25 metres from the stand the chart calls Miami Tech.
var offTheExit = taxiingAt(25.80533, -80.27984, 10, 0)

// miami is Ground there for a pilot who says this, with this plan or none.
func miami(t *testing.T, intent string, slots map[string]string, plan *contract.FlightPlan) *scenario.Harness {
	t.Helper()
	surface := recordedSurface(t, "kmia")
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging(intent, 0.95, slots), Zones: newAuthority(),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			if plan == nil {
				return contract.FlightPlan{}, false, nil
			}
			return *plan, true, nil
		}),
	}))
	require.NoError(t, err)
	return h.Station(contract.StationView{ID: "KMIA_GND", Facility: "KMIA", FrequencyHz: groundChannel}).Tune(groundChannel).World(offTheExit)
}

// landedOn is the aircraft given to Ground by Tower after its landing, and then on Ground's
// channel.
func landedOn(t *testing.T, h *scenario.Harness, runway string) *scenario.Harness {
	t.Helper()
	_, err := h.Tune(towerChannel).Coordination(t.Context(), *towerSays("tower.handoff", runway))
	require.NoError(t, err)
	return h.Tune(groundChannel)
}

func menuOf(t *testing.T, h *scenario.Harness) (first string, keys []string) {
	t.Helper()
	menu, ok, err := h.Menu(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	require.NotEmpty(t, menu.Items)
	for _, item := range menu.Items {
		keys = append(keys, item.Key)
	}
	return menu.Items[0].Key, keys
}

// At a simulated Miami twenty arrivals were offered a pushback there, were pushed and taxied
// out, and took off again.
func TestAnArrivalBesideAStandIsOfferedTheGateAndNoPush(t *testing.T) {
	for name, plan := range map[string]*contract.FlightPlan{
		"no plan":                 nil,
		"filed to here":           {Origin: "KDFW", Destination: "KMIA"},
		"back where it came from": {Origin: "KMIA", Destination: "KDFW"},
		"a local flight":          {Origin: "KMIA", Destination: "KMIA"},
	} {
		t.Run(name, func(t *testing.T) {
			h := miami(t, "taxi_request", nil, plan)
			first, _ := menuOf(t, h)
			require.Equal(t, "pushback", first, "nothing says that it landed")

			first, keys := menuOf(t, landedOn(t, h, "08L"))
			assert.Equal(t, "taxi_gate", first)
			for _, key := range []string{"pushback", "taxi_departure", "taxi_runway"} {
				assert.NotContains(t, keys, key)
			}
		})
	}
}

func TestAnArrivalThatAsksForAPushIsGivenNone(t *testing.T) {
	h := landedOn(t, miami(t, "pushback_request", nil, nil), "08L")
	result, err := h.Pilot(t.Context(), "Miami Ground, TEST123, request pushback")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "no pushback required")
	assert.Nil(t, groundState(t, h).Pushback)
}

func TestAnArrivalThatNamesNowhereIsSentToAGate(t *testing.T) {
	h := landedOn(t, miami(t, "taxi_request", nil, nil), "08L")
	taxi := issuedTaxi(t, h, offTheExit)
	assert.True(t, taxi.Inbound)
	assert.False(t, taxi.DestinationRunway, "%s", taxi.Phrase.Text)
}

// Once parked it may fly again, whether Ground sent it to its stand or it went by itself.
func TestAnArrivalThatHasParkedIsOfferedTheWayOutAgain(t *testing.T) {
	gate := onStand(t, "kmia", "D42")
	t.Run("sent to its gate", func(t *testing.T) {
		h := landedOn(t, miami(t, "taxi_request", map[string]string{"destination": "D42"}, nil), "08L")
		issuedTaxi(t, h, offTheExit)
		require.NotNil(t, groundState(t, h).Landed)
		_, err := h.World(gate).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		state := groundState(t, h)
		require.True(t, state.Parked)
		assert.Nil(t, state.Landed)
		_, keys := menuOf(t, h)
		assert.Contains(t, keys, "taxi_departure")
	})
	t.Run("by itself", func(t *testing.T) {
		_, keys := menuOf(t, landedOn(t, miami(t, "taxi_request", nil, nil), "08L").World(gate))
		assert.Contains(t, keys, "taxi_departure")
	})
}

// Ground's record is about the field it left until its first call here, which comes after
// Tower has given it over.
func TestALandingIsKnownAfterTheRecordOfTheFieldItLeft(t *testing.T) {
	h := miami(t, "radio_check", nil, nil)
	h.Station(contract.StationView{ID: "KDFW_GND", Facility: "KDFW", FrequencyHz: groundChannel})
	_, err := h.Pilot(t.Context(), "radio check")
	require.NoError(t, err)
	require.Equal(t, "KDFW", groundState(t, h).Facility)

	h.Station(contract.StationView{ID: "KMIA_GND", Facility: "KMIA", FrequencyHz: groundChannel})
	landedOn(t, h, "08L")
	_, err = h.Pilot(t.Context(), "radio check")
	require.NoError(t, err)
	require.Equal(t, "KMIA", groundState(t, h).Facility)
	first, _ := menuOf(t, h)
	assert.Equal(t, "taxi_gate", first)
}

// Tower gives an aircraft back after a crossing in the same words, also twice.
func TestTheEndOfACrossingIsNoLanding(t *testing.T) {
	h := miami(t, "taxi_request", map[string]string{"destination": "runway 08R"}, nil)
	issuedTaxi(t, h, offTheExit)
	assert.Nil(t, groundState(t, landedOn(t, h, "08L")).Landed)
}

// At a simulated Miami three arrivals stood there for half an hour each, until their sessions
// ended. Their taxi began at the stand ahead of them, where AAL2344 was parked. The last
// taxiway point, n256, is 49 metres behind them.
func TestAnArrivalBesideATakenStandTaxisFromTheTaxiway(t *testing.T) {
	parked := stopped("AAL2344", 25.805677, -80.279808, scenarioNow)
	parked.Identification = contract.IdentificationReported
	world := offTheExit
	world.Tracks = []contract.Track{parked}
	for name, slots := range map[string]map[string]string{"a gate it names": {"destination": "D42"}, "any gate": nil} {
		t.Run(name, func(t *testing.T) {
			taxi := issuedTaxi(t, landedOn(t, miami(t, "taxi_request", slots, nil), "08L"), world)
			assert.True(t, taxi.Inbound)
			assert.Equal(t, "n256", taxi.Path[0])
			assert.NotContains(t, taxi.Path, "s224")
		})
	}
}

// AAL2344 itself was sent to that stand, which was free, and rolled onto it.
func TestAnArrivalSentToTheStandBesideItGoesStraightThere(t *testing.T) {
	h := landedOn(t, miami(t, "taxi_request", map[string]string{"destination": "gate Miami Tech"}, nil), "08L")
	assert.Equal(t, []string{"s224"}, issuedTaxi(t, h, offTheExit).Path)
}
