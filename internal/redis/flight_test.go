package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func flightRecordStore(t *testing.T, linger time.Duration) (*redisstore.FlightStore, *redisstore.Client) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewFlightStore(client, linger), client
}

func loadFlight(t *testing.T, store *redisstore.FlightStore, flightID string) flight.Record {
	t.Helper()
	record, found, err := store.Load(t.Context(), flightID)
	require.NoError(t, err)
	require.True(t, found, "no record of %s", flightID)
	return record
}

// Controllers read their own aircraft from this record, so a field lost on the
// way in or out is one no controller has.
func TestEverythingAnAircraftReportsIsReadBack(t *testing.T) {
	store, _ := flightRecordStore(t, time.Hour)
	at := time.Now().UTC().Truncate(time.Millisecond)
	selected, transponder := 38_000.0, 3
	reported := contract.AircraftState{
		LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, AltitudeFtMSL: 37_692.5,
		GroundspeedKts: 451, HeadingDeg: 271.5, VerticalSpeedFpm: -1200,
		OnGround: true, SquawkCode: 1541, AircraftType: "A320",
		IndicatedAirspeedKts: 262, PressureAltitudeFt: 38_000, PressureAltitudeKnown: true,
		Cockpit: &contract.Cockpit{SelectedAltitudeFt: &selected, TransponderMode: &transponder},
	}
	require.NoError(t, store.Observe(t.Context(), flight.Observation{
		FlightID: "ACA252", Callsign: "ACA252", AircraftType: "A320", ModeS: 0xC01234,
		ActiveFrequencyHz: 132_450_000, AirportID: "CYOW", Ownship: reported, ObservedAt: at,
	}))

	record := loadFlight(t, store, "ACA252")
	assert.Equal(t, reported, record.Ownship)
	assert.Equal(t, "ACA252", record.Callsign)
	assert.Equal(t, "A320", record.AircraftType)
	assert.Equal(t, 0xC01234, record.ModeS)
	assert.Equal(t, contract.FrequencyHz(132_450_000), record.ActiveFrequencyHz)
	assert.Equal(t, "CYOW", record.AirportID)
	assert.Equal(t, at, record.ObservedAt)
}

// Two consoles read one telemetry stream, so a report can be applied after a
// newer one. It must not put the aircraft back where it was.
func TestAnOlderReportDoesNotMoveTheAircraftBack(t *testing.T) {
	store, _ := flightRecordStore(t, time.Hour)
	at := time.Now().UTC().Truncate(time.Millisecond)
	observe := func(at time.Time, channel contract.FrequencyHz, feet float64) {
		require.NoError(t, store.Observe(t.Context(), flight.Observation{
			FlightID: "ACA252", ActiveFrequencyHz: channel, ObservedAt: at,
			Ownship: contract.AircraftState{AltitudeFtMSL: feet},
		}))
	}
	observe(at, 119_400_000, 5000)
	observe(at.Add(-time.Second), 121_900_000, 4000)

	record := loadFlight(t, store, "ACA252")
	assert.Equal(t, contract.FrequencyHz(119_400_000), record.ActiveFrequencyHz)
	assert.InDelta(t, 5000, record.Ownship.AltitudeFtMSL, 0)
	assert.Equal(t, at, record.ObservedAt)
}

// The client sends a heading and no track, so the track is worked out from
// where the aircraft was a radar sweep ago.
func TestTheGroundTrackIsWhereTheAircraftWentBetweenSweeps(t *testing.T) {
	for name, test := range map[string]struct {
		after       time.Duration
		north, east float64 // degrees moved
		known       bool
		want        float64
	}{
		"north":                       {after: 4 * time.Second, north: 0.01, known: true, want: 0},
		"east":                        {after: 4 * time.Second, east: 0.01, known: true, want: 90},
		"south":                       {after: 4 * time.Second, north: -0.01, known: true, want: 180},
		"west":                        {after: 30 * time.Second, east: -0.01, known: true, want: 270},
		"less than a sweep apart":     {after: 3 * time.Second, north: 0.01},
		"standing still":              {after: 4 * time.Second},
		"after too long without word": {after: 31 * time.Second, north: 0.01},
	} {
		t.Run(name, func(t *testing.T) {
			store, _ := flightRecordStore(t, time.Hour)
			start := time.Now().Add(-time.Minute)
			observe := func(at time.Time, north, east float64) {
				require.NoError(t, store.Observe(t.Context(), flight.Observation{
					FlightID: "ACA252", ObservedAt: at,
					Ownship: contract.AircraftState{LatitudeDeg: 45 + north, LongitudeDeg: -75 + east, HeadingDeg: 33},
				}))
			}
			observe(start, 0, 0)
			first := loadFlight(t, store, "ACA252")
			assert.False(t, first.Ownship.GroundTrackKnown, "one report is not a track")

			observe(start.Add(test.after), test.north, test.east)
			record := loadFlight(t, store, "ACA252")
			require.Equal(t, test.known, record.Ownship.GroundTrackKnown)
			assert.InDelta(t, test.want, record.Ownship.GroundTrackDeg, 0.1)
		})
	}
}

// An aircraft that stops or goes quiet has no track, because the last one may
// not be the direction it goes next.
func TestATrackIsForgottenWhenTheAircraftStops(t *testing.T) {
	store, _ := flightRecordStore(t, time.Hour)
	start := time.Now().Add(-time.Minute)
	for sweep, latitude := range []float64{45, 45.01, 45.01} {
		require.NoError(t, store.Observe(t.Context(), flight.Observation{
			FlightID: "ACA252", ObservedAt: start.Add(time.Duration(sweep) * 5 * time.Second),
			Ownship: contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: -75},
		}))
		record := loadFlight(t, store, "ACA252")
		assert.Equal(t, sweep == 1, record.Ownship.GroundTrackKnown, "sweep %d", sweep)
	}
}

// Turns are delivered at least once and out of order. A controller compares
// this count to tell a silent pilot from one still being transcribed, so an
// old turn read late must not lower it.
func TestTheCountOfTurnsNeverGoesDown(t *testing.T) {
	store, _ := flightRecordStore(t, time.Hour)
	at := time.Now().UTC().Truncate(time.Millisecond)
	tower, ground := contract.FrequencyHz(118_800_000), contract.FrequencyHz(121_900_000)

	require.NoError(t, store.Captured(t.Context(), "ACA252", 4, flight.Keyed{FrequencyHz: tower, At: at}))
	require.NoError(t, store.Captured(t.Context(), "ACA252", 3, flight.Keyed{FrequencyHz: ground, At: at.Add(-time.Minute)}))
	record := loadFlight(t, store, "ACA252")
	assert.Equal(t, uint64(4), record.TurnsCaptured)
	assert.Equal(t, tower, record.KeyedHz, "the radio of the newest call")
	assert.Equal(t, at, record.KeyedAt)

	// A turn whose radio is not certain counts, and says nothing of the radio.
	require.NoError(t, store.Captured(t.Context(), "ACA252", 5, flight.Keyed{At: at.Add(time.Minute)}))
	require.NoError(t, store.Captured(t.Context(), "ACA252", 6, flight.Keyed{FrequencyHz: ground}))
	record = loadFlight(t, store, "ACA252")
	assert.Equal(t, uint64(6), record.TurnsCaptured)
	assert.Equal(t, tower, record.KeyedHz)
	assert.Equal(t, at, record.KeyedAt)
}

// A connected aircraft that has stopped reporting is kept, record and listing
// both; one nobody has a record of is not invented.
func TestKeepingAFlightPutsOffItsExpiry(t *testing.T) {
	store, client := flightRecordStore(t, time.Hour)
	longAgo := time.Now().Add(-2 * time.Hour)
	for _, id := range []string{"quiet", "gone"} {
		require.NoError(t, store.Opened(t.Context(), id, "install", 1, longAgo))
	}
	require.NoError(t, client.Raw().PExpire(t.Context(), client.Key("flight", "quiet"), time.Minute).Err())

	require.NoError(t, store.Keep(t.Context(), "quiet", "never-seen"))
	require.NoError(t, store.Keep(t.Context()), "a console holding nothing keeps nothing")

	left, err := client.Raw().PTTL(t.Context(), client.Key("flight", "quiet")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 50*time.Minute)

	listed, err := store.List(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 1, "a flight unheard for longer than the linger leaves the list")
	assert.Equal(t, "quiet", listed[0].ID)
	_, found, err := store.Load(t.Context(), "never-seen")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestFlightsAreListedMostRecentlyHeardFirst(t *testing.T) {
	store, client := flightRecordStore(t, 0)
	now := time.Now()
	for id, ago := range map[string]time.Duration{"oldest": 3 * time.Minute, "newest": time.Second, "expired": 2 * time.Minute, "middle": time.Minute} {
		require.NoError(t, store.Observe(t.Context(), flight.Observation{FlightID: id, ObservedAt: now.Add(-ago)}))
	}
	// Still on the index, its record already gone.
	require.NoError(t, client.Raw().Del(t.Context(), client.Key("flight", "expired")).Err())

	listed, err := store.List(t.Context())
	require.NoError(t, err)
	var ids []string
	for _, record := range listed {
		ids = append(ids, record.ID)
	}
	assert.Equal(t, []string{"newest", "middle", "oldest"}, ids)
}

// Instruments this build cannot read are a cockpit nobody reported. The rest
// of the aircraft is still there.
func TestAnUnreadableCockpitDoesNotLoseTheAircraft(t *testing.T) {
	store, client := flightRecordStore(t, time.Hour)
	require.NoError(t, store.Observe(t.Context(), flight.Observation{
		FlightID: "ACA252", Callsign: "ACA252", ObservedAt: time.Now(),
	}))
	require.NoError(t, client.Raw().HSet(t.Context(), client.Key("flight", "ACA252"), "cockpit", "{half").Err())

	record := loadFlight(t, store, "ACA252")
	assert.Nil(t, record.Ownship.Cockpit)
	assert.Equal(t, "ACA252", record.Callsign)
}

// A fact that names no flight would be filed under a key every such fact
// shared.
func TestAFlightFactMustNameItsFlight(t *testing.T) {
	store, _ := flightRecordStore(t, time.Hour)
	ctx, now := t.Context(), time.Now()
	require.Error(t, store.Opened(ctx, " ", "install", 1, now))
	require.Error(t, store.Capable(ctx, "", 1, nil, ""))
	require.Error(t, store.Observe(ctx, flight.Observation{ObservedAt: now}))
	require.Error(t, store.Observe(ctx, flight.Observation{FlightID: "ACA252"}), "a report with no time cannot be ordered")
	require.Error(t, store.Captured(ctx, "", 1, flight.Keyed{}))
	require.Error(t, store.Captured(ctx, "ACA252", 0, flight.Keyed{}), "ordinals begin at one")

	listed, err := store.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

// A fact Redis did not take is reported, so the entry it came from is read
// again rather than acknowledged.
func TestAFlightFactRedisDidNotTakeIsAnError(t *testing.T) {
	store, client := flightRecordStore(t, time.Hour)
	require.NoError(t, client.Close())
	ctx, now := t.Context(), time.Now()
	require.Error(t, store.Opened(ctx, "ACA252", "install", 1, now))
	require.Error(t, store.Capable(ctx, "ACA252", 1, nil, ""))
	require.Error(t, store.Closed(ctx, "ACA252", 1, now))
	require.Error(t, store.Keep(ctx, "ACA252"))
	require.Error(t, store.Observe(ctx, flight.Observation{FlightID: "ACA252", ObservedAt: now}))
	require.Error(t, store.Captured(ctx, "ACA252", 1, flight.Keyed{}))
	_, err := store.List(ctx)
	require.Error(t, err)
	_, _, err = store.Load(ctx, "ACA252")
	require.Error(t, err, "an outage is not a flight nobody knows")
}

// The aircraft the console flies are most of the flights, and none of what is
// asked about the people: their records are left unread.
func TestThePilotsAreListedWithoutTheConsolesOwnAircraft(t *testing.T) {
	store, _ := flightRecordStore(t, time.Hour)
	ctx, now := t.Context(), time.Now()
	for i, id := range []string{flight.SimulatedPrefix + "JZA450", "ACA252", flight.SimulatedPrefix + "DAL1149", "N172SP"} {
		require.NoError(t, store.Observe(ctx, flight.Observation{
			FlightID: id, Callsign: id, ObservedAt: now.Add(time.Duration(i) * time.Second),
		}))
	}
	pilots, err := store.ListPilots(ctx)
	require.NoError(t, err)
	require.Len(t, pilots, 2)
	assert.Equal(t, "N172SP", pilots[0].ID, "newest first, as the whole list is")
	assert.Equal(t, "ACA252", pilots[1].ID)

	everybody, err := store.List(ctx)
	require.NoError(t, err)
	assert.Len(t, everybody, 4)
}

// Who hears a channel is asked for every transmission, and most flights are on
// another: only the channel's own list is read. A flight that retunes leaves
// the list it was on, and one keying a channel is on that one too.
func TestTheFlightsOnAChannelAreListedWithoutTheOthers(t *testing.T) {
	t.Run("redis", func(t *testing.T) {
		store, _ := flightRecordStore(t, time.Hour)
		theFlightsOnAChannel(t, store)
	})
	t.Run("standalone", func(t *testing.T) {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: "", Prefix: redistest.Prefix(t)})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		theFlightsOnAChannel(t, redisstore.NewFlightStore(client, time.Hour))
	})
}

func theFlightsOnAChannel(t *testing.T, store *redisstore.FlightStore) {
	ctx, now := t.Context(), time.Now()
	const ground, tower = contract.FrequencyHz(121_900_000), contract.FrequencyHz(118_700_000)
	tuned := func(id string, channel contract.FrequencyHz, after time.Duration) {
		require.NoError(t, store.Observe(ctx, flight.Observation{
			FlightID: id, ObservedAt: now.Add(after), ActiveFrequencyHz: channel,
		}))
	}
	on := func(channel contract.FrequencyHz) []string {
		records, err := store.ListOn(ctx, channel)
		require.NoError(t, err)
		ids := make([]string, len(records))
		for i, record := range records {
			ids[i] = record.ID
		}
		return ids
	}
	tuned("ACA252", ground, 0)
	tuned("N172SP", ground, time.Second)
	tuned("JZA450", tower, 2*time.Second)
	assert.Equal(t, []string{"N172SP", "ACA252"}, on(ground), "newest first, as the whole list is")
	assert.Equal(t, []string{"JZA450"}, on(tower))

	tuned("ACA252", tower, 3*time.Second)
	assert.Equal(t, []string{"N172SP"}, on(ground), "it has left")
	assert.Equal(t, []string{"ACA252", "JZA450"}, on(tower))

	tuned("ACA252", ground, time.Second)
	assert.Equal(t, []string{"N172SP"}, on(ground), "an older report arriving late moves nobody")

	require.NoError(t, store.Captured(ctx, "JZA450", 1, flight.Keyed{FrequencyHz: ground, At: now.Add(4 * time.Second)}))
	assert.Equal(t, []string{"JZA450", "N172SP"}, on(ground), "keying a channel is being on it")
	assert.Empty(t, on(contract.FrequencyHz(120_100_000)))
}
