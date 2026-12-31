package flight_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const groundChannel contract.FrequencyHz = 121_800_000

// lease is a stand-in for the ownership store, so a test can put a flight on a
// console or take it off one without a socket existing.
type lease struct {
	console string
	epoch   uint64
	held    bool
}

func (l *lease) Holder(context.Context, string) (string, uint64, bool) {
	return l.console, l.epoch, l.held
}

func (l *lease) Holders(_ context.Context, flightIDs []string) (map[string]flight.Holding, error) {
	holders := map[string]flight.Holding{}
	for _, id := range flightIDs {
		if l.held {
			holders[id] = flight.Holding{Console: l.console, Epoch: l.epoch}
		}
	}
	return holders, nil
}

func store(t *testing.T) *redisstore.FlightStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewFlightStore(client, 0)
}

func TestConnectednessComesFromTheLeaseAndNotFromStorage(t *testing.T) {
	projected := store(t)
	held := &lease{console: "console-a", epoch: 7, held: true}
	flights := flight.New(projected, held, flight.FlightsConfig{})
	require.NoError(t, projected.Opened(t.Context(), "N172SP", "install-1", 0, time.Now()))

	record, found, err := flights.Get(t.Context(), "N172SP")
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, record.Connected)
	assert.Equal(t, "console-a", record.Console)
	assert.Equal(t, uint64(7), record.Epoch)

	// The console holding it is killed outright and never says so. A stored
	// flag would leave this flight connected to an instance that no longer
	// exists.
	held.held = false
	record, _, err = flights.Get(t.Context(), "N172SP")
	require.NoError(t, err)
	assert.False(t, record.Connected)
	assert.Empty(t, record.Console)
	assert.Zero(t, record.Epoch)
}

func TestAddressabilityNeedsAFreshReportOnTheRightChannel(t *testing.T) {
	now := time.Now()
	tuned := flight.Record{
		Connected: true, ActiveFrequencyHz: groundChannel, ObservedAt: now.Add(-2 * time.Second),
	}
	assert.True(t, tuned.Addressable(groundChannel, flight.DefaultFreshness, now))

	assert.False(t, tuned.Addressable(118_600_000, flight.DefaultFreshness, now),
		"a controller may not speak to a flight that is not on its frequency")

	stale := tuned
	stale.ObservedAt = now.Add(-time.Minute)
	assert.False(t, stale.Addressable(groundChannel, flight.DefaultFreshness, now),
		"a minute of silence is not evidence the pilot is still listening")

	gone := tuned
	gone.Connected = false
	assert.False(t, gone.Addressable(groundChannel, flight.DefaultFreshness, now))
}

// A pilot's call while telemetry is stalled is the cockpit's own reading of
// its radio, so the reply goes to that channel; a telemetry frame after it
// saying another channel wins.
func TestAPilotsOwnCallMakesThemAddressableOnItsChannel(t *testing.T) {
	now := time.Now()
	paused := flight.Record{
		Connected: true, ActiveFrequencyHz: groundChannel, ObservedAt: now.Add(-15 * time.Second),
		KeyedHz: groundChannel, KeyedAt: now.Add(-time.Second),
	}
	require.False(t, (&flight.Record{
		Connected: true, ActiveFrequencyHz: groundChannel, ObservedAt: paused.ObservedAt,
	}).Addressable(groundChannel, flight.DefaultFreshness, now), "the telemetry alone is stale")
	assert.True(t, paused.Addressable(groundChannel, flight.DefaultFreshness, now),
		"a pilot who called a second ago on the channel is listening on it")
	assert.False(t, paused.Addressable(118_600_000, flight.DefaultFreshness, now))

	long := paused
	long.KeyedAt = now.Add(-time.Minute)
	assert.False(t, long.Addressable(groundChannel, flight.DefaultFreshness, now),
		"a call a minute ago is no more evidence than telemetry a minute ago")

	retuned := paused
	retuned.ActiveFrequencyHz, retuned.ObservedAt = 118_600_000, now
	assert.False(t, retuned.Addressable(groundChannel, flight.DefaultFreshness, now),
		"telemetry after the call says the pilot has left")

	gone := paused
	gone.Connected = false
	assert.False(t, gone.Addressable(groundChannel, flight.DefaultFreshness, now))
}

// The keyed radio is kept newest first, because turns arrive at least once and
// out of order on recovery.
func TestTheNewestKeyedRadioIsKept(t *testing.T) {
	projected := store(t)
	newer := time.Now().Truncate(time.Millisecond)
	require.NoError(t, projected.Captured(t.Context(), "N172SP", 2,
		flight.Keyed{FrequencyHz: groundChannel, At: newer}))
	require.NoError(t, projected.Captured(t.Context(), "N172SP", 1,
		flight.Keyed{FrequencyHz: 118_600_000, At: newer.Add(-5 * time.Second)}))
	require.NoError(t, projected.Captured(t.Context(), "N172SP", 3, flight.Keyed{}))

	record, found, err := projected.Load(t.Context(), "N172SP")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, groundChannel, record.KeyedHz)
	assert.True(t, record.KeyedAt.Equal(newer), "keyed at %v, want %v", record.KeyedAt, newer)
	assert.Equal(t, uint64(3), record.TurnsCaptured)
}

// Presence and telemetry are separate streams with separate consumers, and
// nothing orders them against each other. A slow entry must not overwrite a
// newer position with a stale one.
func TestAnOlderObservationDoesNotOverwriteANewerOne(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	newer := time.Now().Truncate(time.Millisecond)
	older := newer.Add(-5 * time.Second)

	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "N172SP", Callsign: "JIA5419", AircraftType: "SR22", ModeS: 0x1F,
		ActiveFrequencyHz: groundChannel, ObservedAt: newer,
		Ownship: contract.AircraftState{AltitudeFtMSL: 3000},
	}))
	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "N172SP", Callsign: "WRONG", AircraftType: "CRJ7", ModeS: 0xCAFE,
		ActiveFrequencyHz: 118_600_000, ObservedAt: older,
		Ownship: contract.AircraftState{AltitudeFtMSL: 100},
	}))

	record, found, err := flights.Get(t.Context(), "N172SP")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, groundChannel, record.ActiveFrequencyHz)
	assert.Equal(t, "JIA5419", record.Callsign)
	assert.Equal(t, "SR22", record.AircraftType)
	assert.Equal(t, 0x1F, record.ModeS)
	assert.InDelta(t, 3000, record.Ownship.AltitudeFtMSL, 1e-9)
}

// A controller that assigns a code has to be able to see whether the aircraft
// is squawking it.
func TestTheProjectionCarriesTheCodeTheAircraftIsSquawking(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "N172SP", Callsign: "JIA5419", ObservedAt: time.Now(),
		ActiveFrequencyHz: groundChannel,
		Ownship: contract.AircraftState{
			LatitudeDeg: 45.32, LongitudeDeg: -75.67, AltitudeFtMSL: 374,
			OnGround: true, SquawkCode: 4231,
		},
	}))

	record, found, err := flights.Get(t.Context(), "N172SP")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 4231, record.Ownship.SquawkCode)
	assert.True(t, record.Ownship.OnGround)
	assert.InDelta(t, 45.32, record.Ownship.LatitudeDeg, 1e-9)
	assert.InDelta(t, -75.67, record.Ownship.LongitudeDeg, 1e-9)
	assert.InDelta(t, 374, record.Ownship.AltitudeFtMSL, 1e-9)
}

func TestAFlightNobodyHasHeardFromIsNotFound(t *testing.T) {
	flights := flight.New(store(t), &lease{}, flight.FlightsConfig{})
	_, found, err := flights.Get(t.Context(), "never-flew")
	require.NoError(t, err)
	assert.False(t, found)
}

// The filed callsign outranks the simulator's: an aircraft whose sim reports
// its tail number while its plan says ACA123 is ACA123 on the radio.
func TestAFiledCallsignOutranksTheSimulators(t *testing.T) {
	projected := store(t)
	require.NoError(t, projected.Opened(t.Context(), "N172SP", "install-1", 0, time.Now()))
	flights := flight.New(projected, &lease{held: true},
		flight.FlightsConfig{Filed: filedAs(map[string]string{"N172SP": "ACA123"})})

	record, found, err := flights.Get(t.Context(), "N172SP")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "ACA123", record.Callsign)
}

// Most aircraft in a simulator have filed nothing, and they are worked anyway.
func TestWithNothingFiledTheSimulatorsAnswerStands(t *testing.T) {
	projected := store(t)
	require.NoError(t, projected.Opened(t.Context(), "N172SP", "install-1", 0, time.Now()))
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{Filed: filedAs(nil)})

	record, found, err := flights.Get(t.Context(), "N172SP")
	require.NoError(t, err)
	require.True(t, found)
	assert.Empty(t, record.Callsign, "the projection has none, and none is invented")
}

type filedCallsigns map[string]string

func filedAs(m map[string]string) filedCallsigns { return m }

func (f filedCallsigns) Callsign(_ context.Context, flightID string) (string, bool, error) {
	callsign, found := f[flightID]
	return callsign, found, nil
}

func (f filedCallsigns) Callsigns(_ context.Context, flightIDs []string) (map[string]string, error) {
	callsigns := map[string]string{}
	for _, id := range flightIDs {
		if callsign, found := f[id]; found {
			callsigns[id] = callsign
		}
	}
	return callsigns, nil
}

// Everything a controller is told about its own aircraft must survive the
// store: indicated airspeed, pressure altitude, which a flight level is
// compared with, and the aircraft type on the ownship.
func TestTheProjectionCarriesSpeedTypeAndPressureAltitude(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "ACA21", Callsign: "ACA21", AircraftType: "A319", ObservedAt: time.Now(),
		ActiveFrequencyHz: groundChannel,
		Ownship: contract.AircraftState{
			LatitudeDeg: 43.5, LongitudeDeg: -79.4, AltitudeFtMSL: 37692,
			IndicatedAirspeedKts: 260, AircraftType: "A319",
			PressureAltitudeFt: 38000, PressureAltitudeKnown: true,
		},
	}))

	record, found, err := flights.Get(t.Context(), "ACA21")
	require.NoError(t, err)
	require.True(t, found)
	assert.InDelta(t, 260, record.Ownship.IndicatedAirspeedKts, 1e-9)
	assert.Equal(t, "A319", record.Ownship.AircraftType)
	assert.True(t, record.Ownship.PressureAltitudeKnown)
	assert.InDelta(t, 38000, record.Ownship.PressureAltitudeFt, 1e-9)
	assert.InDelta(t, 38000, record.Ownship.ReadoutFt(true), 1e-9)
}

// What the instruments are set to is written to the record and read back out
// of it, because a field not written there is a field no controller has.
func TestTheProjectionCarriesTheCockpit(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	selected, baro, mode := 39000.0, 29.92, 3
	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "ACA255", Callsign: "ACA255", ObservedAt: time.Now(), ActiveFrequencyHz: groundChannel,
		Ownship: contract.AircraftState{LatitudeDeg: 46.98, LongitudeDeg: -82.29, AltitudeFtMSL: 38748,
			Cockpit: &contract.Cockpit{SelectedAltitudeFt: &selected, BaroSettingInHg: &baro, TransponderMode: &mode}},
	}))
	record, found, err := flights.Get(t.Context(), "ACA255")
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, record.Ownship.Cockpit)
	assert.InDelta(t, 39000, *record.Ownship.Cockpit.SelectedAltitudeFt, 1e-9)
	assert.InDelta(t, 29.92, *record.Ownship.Cockpit.BaroSettingInHg, 1e-9)
	assert.Nil(t, record.Ownship.Cockpit.SelectedHeadingDeg)
	assert.Equal(t, 3, *record.Ownship.Cockpit.TransponderMode)

	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "ACA255", Callsign: "ACA255", ObservedAt: time.Now().Add(time.Second), ActiveFrequencyHz: groundChannel,
		Ownship: contract.AircraftState{LatitudeDeg: 46.98, LongitudeDeg: -82.29},
	}))
	record, _, err = flights.Get(t.Context(), "ACA255")
	require.NoError(t, err)
	assert.Nil(t, record.Ownship.Cockpit, "a frame with no cockpit leaves none, not the last one")
}

func TestAChannelIsAudibleOnlyToARealPilotOnIt(t *testing.T) {
	now := time.Now()
	on := func(id string, hz contract.FrequencyHz) flight.Record {
		return flight.Record{ID: id, Connected: true, ActiveFrequencyHz: hz, ObservedAt: now}
	}
	const channel = contract.FrequencyHz(121900000)
	ai := on(flight.SimulatedPrefix+"JZA450", channel)
	assert.False(t, flight.Audible([]flight.Record{ai}, ai.ID, channel, flight.DefaultFreshness, now), "only the console's own aircraft")
	assert.False(t, flight.Audible([]flight.Record{ai, on("real", 118800000)}, ai.ID, channel, flight.DefaultFreshness, now),
		"a real pilot on another channel")
	stale := on("real", channel)
	stale.ObservedAt = now.Add(-time.Minute)
	assert.False(t, flight.Audible([]flight.Record{ai, stale}, ai.ID, channel, flight.DefaultFreshness, now), "one not heard from lately")
	assert.True(t, flight.Audible([]flight.Record{ai, on("real", channel)}, ai.ID, channel, flight.DefaultFreshness, now))
}

func TestAPilotWhoseReportsStoppedOnTheChannelIsPausedForAWhile(t *testing.T) {
	now := time.Now()
	const channel = contract.FrequencyHz(121900000)
	silent := func(for_ time.Duration, hz contract.FrequencyHz) flight.Record {
		return flight.Record{ID: "ACA252", Connected: true, ActiveFrequencyHz: hz, ObservedAt: now.Add(-for_)}
	}
	paused := func(r flight.Record) bool { return r.Paused(channel, 10*time.Second, 30*time.Second, now) }
	assert.False(t, paused(silent(time.Second, channel)), "still reporting: addressable, not paused")
	assert.True(t, paused(silent(20*time.Second, channel)))
	assert.False(t, paused(silent(time.Minute, channel)), "silent past the grace: gone")
	assert.False(t, paused(silent(20*time.Second, 118800000)), "last heard on another channel")
	gone := silent(20*time.Second, channel)
	gone.Connected = false
	assert.False(t, paused(gone), "disconnected")
}

// A pilot's own call after the last report is their last word on where they
// are: reports that stopped on one channel do not hold its line for a pilot
// who has since called on another, and that other's line does wait for them.
func TestAPausedPilotIsOnTheChannelTheyLastCalledOn(t *testing.T) {
	now := time.Now()
	called := flight.Record{
		Connected: true, ActiveFrequencyHz: groundChannel, ObservedAt: now.Add(-25 * time.Second),
		KeyedHz: 118_600_000, KeyedAt: now.Add(-20 * time.Second),
	}
	assert.True(t, called.Paused(118_600_000, 0, 30*time.Second, now))
	assert.False(t, called.Paused(groundChannel, 0, 30*time.Second, now))
	assert.False(t, called.Paused(0, 0, 30*time.Second, now), "no channel is nobody's")
	assert.False(t, called.Paused(118_600_000, 0, 5*time.Second, now), "past the grace they are gone")
}

// leases is who holds each flight, where anybody does.
type leases map[string]string

func (l leases) Holder(_ context.Context, flightID string) (string, uint64, bool) {
	console, held := l[flightID]
	return console, 7, held
}

func (l leases) Holders(_ context.Context, flightIDs []string) (map[string]flight.Holding, error) {
	holders := map[string]flight.Holding{}
	for _, id := range flightIDs {
		if console, held := l[id]; held {
			holders[id] = flight.Holding{Console: console, Epoch: 7}
		}
	}
	return holders, nil
}

// Everybody listed carries what one flight asked for by name does: who holds
// it now, what its plan calls it, and, where the console holding it went
// without a word, that it went when it was last heard from.
func TestEveryFlightListedIsJoinedWithItsLeaseAndItsPlan(t *testing.T) {
	projected := store(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	for id, seen := range map[string]time.Time{"held": at, "lost": at.Add(-5 * time.Second)} {
		require.NoError(t, projected.Observe(t.Context(), flight.Observation{
			FlightID: id, Callsign: id, ObservedAt: seen, ActiveFrequencyHz: groundChannel,
			Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67},
		}))
	}
	flights := flight.New(projected, leases{"held": "console-a"},
		flight.FlightsConfig{Filed: filedAs(map[string]string{"held": " ACA123 "})})

	records, err := flights.List(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 2)
	byID := map[string]flight.Record{}
	for _, record := range records {
		byID[record.ID] = record
	}
	held, lost := byID["held"], byID["lost"]
	assert.True(t, held.Connected)
	assert.Equal(t, "console-a", held.Console)
	assert.Equal(t, "ACA123", held.Callsign)
	assert.False(t, lost.Connected)
	assert.Empty(t, lost.Console)
	assert.Equal(t, "lost", lost.Callsign)
	assert.True(t, lost.DisconnectedAt.Equal(at.Add(-5*time.Second)), "gone at %v", lost.DisconnectedAt)
}

// Whether a person hears a channel turns on the people and the speaker alone,
// so those are all that is read: the answer is the one the whole list gives,
// for a speaker the console flies as for a pilot.
func TestThePilotsAndTheSpeakerAnswerAsTheWholeListDoes(t *testing.T) {
	projected := store(t)
	ctx, now := t.Context(), time.Now()
	const ground = contract.FrequencyHz(121_900_000)
	see := func(id string, latitude, longitude float64) {
		require.NoError(t, projected.Opened(ctx, id, "install-"+id, 0, now))
		require.NoError(t, projected.Observe(ctx, flight.Observation{FlightID: id, ObservedAt: now,
			ActiveFrequencyHz: ground,
			Ownship:           contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: 373, OnGround: true}}))
	}
	near, far := flight.SimulatedPrefix+"JZA450", flight.SimulatedPrefix+"DAL1149"
	see("ottawa", 45.320, -75.665)
	see(near, 45.326, -75.646)
	see(far, 35.042, -89.977)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})

	pilots, err := flights.Pilots(ctx)
	require.NoError(t, err)
	require.Len(t, pilots, 1)
	assert.Equal(t, "ottawa", pilots[0].ID)
	assert.True(t, pilots[0].Connected, "who holds it is read for these as for the whole list")

	everybody, err := flights.List(ctx)
	require.NoError(t, err)
	for _, speaker := range []string{near, far, "ottawa", flight.SimulatedPrefix + "never-seen"} {
		hearers, err := flights.Hearers(ctx, speaker)
		require.NoError(t, err)
		assert.Equal(t, flight.Audible(everybody, speaker, ground, flight.DefaultFreshness, now),
			flight.Audible(hearers, speaker, ground, flight.DefaultFreshness, now), speaker)
	}
	hearers, err := flights.Hearers(ctx, far)
	require.NoError(t, err)
	assert.False(t, flight.Audible(hearers, far, ground, flight.DefaultFreshness, now), "out of the pilot's range")
	assert.Len(t, hearers, 2, "the pilot and the speaker, not the other aircraft the console flies")
}

// Who else hears a transmission turns on the flights on its channel and the
// speaker, so those are all that is read: the answer is the one the whole list
// gives, when the speaker is on another channel and when nobody has seen it too.
func TestTheChannelsFlightsAndTheSpeakerAnswerAsTheWholeListDoes(t *testing.T) {
	projected := store(t)
	ctx, now := t.Context(), time.Now()
	const ground, tower = contract.FrequencyHz(121_900_000), contract.FrequencyHz(118_700_000)
	see := func(id string, channel contract.FrequencyHz, latitude, longitude float64) {
		require.NoError(t, projected.Opened(ctx, id, "install-"+id, 0, now))
		require.NoError(t, projected.Observe(ctx, flight.Observation{FlightID: id, ObservedAt: now,
			ActiveFrequencyHz: channel,
			Ownship:           contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: 373, OnGround: true}}))
	}
	near, far := flight.SimulatedPrefix+"JZA450", flight.SimulatedPrefix+"DAL1149"
	see("ottawa", ground, 45.320, -75.665)
	see(near, ground, 45.326, -75.646)
	see(far, ground, 35.042, -89.977)
	see("airborne", tower, 45.330, -75.660)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})

	everybody, err := flights.List(ctx)
	require.NoError(t, err)
	ids := func(records []flight.Record) []string {
		out := make([]string, len(records))
		for i, record := range records {
			out[i] = record.ID
		}
		slices.Sort(out)
		return out
	}
	for _, channel := range []contract.FrequencyHz{ground, tower} {
		for _, speaker := range []string{"ottawa", near, far, "airborne", "never-seen"} {
			on, err := flights.On(ctx, speaker, channel)
			require.NoError(t, err)
			assert.Equal(t, ids(flight.Listening(everybody, speaker, channel, flight.DefaultFreshness, now)),
				ids(flight.Listening(on, speaker, channel, flight.DefaultFreshness, now)), "%s on %d", speaker, channel)
		}
	}
	on, err := flights.On(ctx, "airborne", ground)
	require.NoError(t, err)
	assert.Len(t, on, 4, "the three on Ground and the speaker, who is on Tower")
	assert.True(t, on[0].Connected, "who holds it is read for these as for the whole list")
}
