package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// A refresh is the pilot saying "this one now": whichever console writes last,
// every one of them clears the aircraft to where the newest plan goes.
func TestTheNewestFiledPlanIsTheOneCleared(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewFlightPlanStore(first, 0), redisstore.NewFlightPlanStore(second, 0)
	ctx := t.Context()
	filed := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	plan := func(destination string, at time.Time) flightplan.Plan {
		return flightplan.Plan{
			FlightID: "flight-1", Callsign: "ACA123", Origin: "CYOW", Destination: destination,
			Route: "DCT PLYMH", Fixes: []flightplan.Fix{{Ident: "PLYMH", LatDeg: 45, LonDeg: -76}}, FiledAt: at,
		}
	}

	_, found, err := b.Get(ctx, "flight-1")
	require.NoError(t, err)
	assert.False(t, found, "nothing filed")

	require.NoError(t, a.Save(ctx, plan("CYYZ", filed)))
	require.NoError(t, b.Save(ctx, plan("CYUL", filed.Add(time.Minute))))
	require.NoError(t, a.Save(ctx, plan("KBOS", filed.Add(-time.Minute))), "a late write is dropped, not a failure")

	standing, found, err := a.Get(ctx, "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, plan("CYUL", filed.Add(time.Minute)), standing)

	_, found, err = a.Get(ctx, "flight-2")
	require.NoError(t, err)
	assert.False(t, found, "one flight's plan is not another's")
}

// A plan filed before pushback is still the plan on arrival.
func TestAFiledPlanOutlivesALongHaulFlight(t *testing.T) {
	client := isolatedClient(t)
	require.NoError(t, redisstore.NewFlightPlanStore(client, 0).Save(t.Context(),
		flightplan.Plan{FlightID: "flight-1", Destination: "CYYZ", FiledAt: time.Now()}))
	left, err := client.Raw().PTTL(t.Context(), client.Key("flight-plan", "flight-1")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 20*time.Hour)
}

func TestAPlanThatClearsNobodyAnywhereDoesNotReplaceOneThatDoes(t *testing.T) {
	store := redisstore.NewFlightPlanStore(isolatedClient(t), 0)
	now := time.Now().UTC()
	require.NoError(t, store.Save(t.Context(), flightplan.Plan{FlightID: "flight-1", Destination: "CYYZ", FiledAt: now}))
	assert.ErrorContains(t, store.Save(t.Context(), flightplan.Plan{FlightID: "flight-1", FiledAt: now.Add(time.Minute)}), "destination")

	standing, found, err := store.Get(t.Context(), "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYYZ", standing.Destination)
	_, _, err = store.Get(t.Context(), " ")
	assert.Error(t, err, "a plan is read for a flight")
}

// Two plans inside one second are still one after the other, however many
// digits their times were written with.
func TestThePlanFiledAMomentLaterIsTheOneCleared(t *testing.T) {
	filed := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	toronto := time.FixedZone("EST", -5*60*60)
	for name, times := range map[string][2]time.Time{
		"a whole second and a half": {filed, filed.Add(500 * time.Millisecond)},
		"a tenth and a hundredth":   {filed.Add(100 * time.Millisecond), filed.Add(110 * time.Millisecond)},
		"another zone":              {filed, filed.Add(time.Minute).In(toronto)},
	} {
		t.Run(name, func(t *testing.T) {
			store := redisstore.NewFlightPlanStore(isolatedClient(t), 0)
			save := func(destination string, at time.Time) {
				require.NoError(t, store.Save(t.Context(), flightplan.Plan{FlightID: "flight-1", Destination: destination, FiledAt: at}))
			}
			save("CYYZ", times[0])
			save("CYUL", times[1])
			save("CYYZ", times[0])
			standing, _, err := store.Get(t.Context(), "flight-1")
			require.NoError(t, err)
			assert.Equal(t, "CYUL", standing.Destination)
		})
	}
}
