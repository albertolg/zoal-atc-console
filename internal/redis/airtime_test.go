package redis_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func airtimeStore(t *testing.T) *redisstore.AirtimeStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewAirtimeStore(client, 0)
}

func queued(id string, duty transmission.Duty, decidedAt time.Time) transmission.Waiting {
	return transmission.Waiting{
		ID: id, Station: "CYOW_GND", Duty: duty, QueuedAt: decidedAt,
		Decided: event.Envelope{
			ID: id, Type: event.TypeControllerOutcome,
			SchemaVersion: event.SchemaVersionV1, OccurredAt: decidedAt,
			Payload: []byte(`{}`),
		},
	}
}

func drainOrder(t *testing.T, store *redisstore.AirtimeStore, consumer string) []string {
	t.Helper()
	var order []string
	for {
		waiting, found, err := store.Next(t.Context(), "CYOW_GND", consumer)
		require.NoError(t, err)
		if !found {
			return order
		}
		order = append(order, waiting.ID)
		require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", consumer, waiting.ID))
	}
}

// Two consoles working one position must not both transmit on its frequency.
func TestOnlyOneConsoleHoldsAStationsMicrophone(t *testing.T) {
	store := airtimeStore(t)

	first, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	assert.True(t, first)

	second, err := store.Claim(t.Context(), "CYOW_GND", "console-b", time.Minute)
	require.NoError(t, err)
	assert.False(t, second, "two consoles talking on one frequency is the thing this prevents")

	// The holder retaking its own claim refreshes it, which is what makes a
	// drain spanning several transmissions safe.
	again, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	assert.True(t, again)

	require.NoError(t, store.Yield(t.Context(), "CYOW_GND", "console-a"))
	after, err := store.Claim(t.Context(), "CYOW_GND", "console-b", time.Minute)
	require.NoError(t, err)
	assert.True(t, after, "a station put down is a station somebody else can work")
}

// Priority is by duty before arrival, so a safety alert overtakes an ordinary
// instruction queued ahead of it.
func TestASafetyAlertGoesOutAheadOfOrdinaryWork(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	require.NoError(t, store.Wait(t.Context(), queued("taxi-1", transmission.DutyRoutine, base)))
	require.NoError(t, store.Wait(t.Context(), queued("taxi-2", transmission.DutyRoutine, base.Add(time.Second))))
	// Decided last and said first.
	require.NoError(t, store.Wait(t.Context(), queued("alert", transmission.DutyImmediate, base.Add(2*time.Second))))

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	assert.Equal(t, []string{"alert", "taxi-1", "taxi-2"}, drainOrder(t, store, "console-a"),
		"the alert first, then ordinary work in the order the pilots called")
}

// Within one duty the frequency answers pilots in the order they called, not
// the order the outcomes happened to reach this worker.
func TestOrdinaryWorkRunsInTheOrderThePilotsCalled(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	// Queued out of order: the later decision arrives first.
	require.NoError(t, store.Wait(t.Context(), queued("second", transmission.DutyRoutine, base.Add(5*time.Second))))
	require.NoError(t, store.Wait(t.Context(), queued("first", transmission.DutyRoutine, base)))

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	assert.Equal(t, []string{"first", "second"}, drainOrder(t, store, "console-a"))
}

// The outcome stream delivers at least once, and the same words queued twice
// would be said twice.
func TestTheSameOutcomeQueuesOneTransmission(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	entry := queued("taxi-1", transmission.DutyRoutine, base)
	require.NoError(t, store.Wait(t.Context(), entry))
	require.NoError(t, store.Wait(t.Context(), entry))
	// A redelivery with a later time must keep its original place in the queue.
	later := queued("taxi-1", transmission.DutyRoutine, base.Add(time.Minute))
	require.NoError(t, store.Wait(t.Context(), later))
	require.NoError(t, store.Wait(t.Context(), queued("taxi-2", transmission.DutyRoutine, base.Add(time.Second))))

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	assert.Equal(t, []string{"taxi-1", "taxi-2"}, drainOrder(t, store, "console-a"),
		"said once, and still in the place it was waiting in")
}

// A console whose lease lapsed must not go on transmitting on a frequency
// somebody else has picked up.
func TestAConsoleThatLostTheStationSaysNothingMore(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)
	require.NoError(t, store.Wait(t.Context(), queued("taxi-1", transmission.DutyRoutine, base)))

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", 150*time.Millisecond)
	require.NoError(t, err)
	require.True(t, held)

	require.Eventually(t, func() bool {
		taken, err := store.Claim(t.Context(), "CYOW_GND", "console-b", time.Minute)
		return err == nil && taken
	}, 3*time.Second, 25*time.Millisecond, "an abandoned microphone lapses")

	_, found, err := store.Next(t.Context(), "CYOW_GND", "console-a")
	require.NoError(t, err)
	assert.False(t, found, "the old holder is told nothing, rather than talking over the new one")

	// Nor can it remove an entry from the queue.
	require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", "console-a", "taxi-1"))
	waiting, found, err := store.Next(t.Context(), "CYOW_GND", "console-b")
	require.NoError(t, err)
	require.True(t, found, "the transmission is still there for whoever holds the station")
	assert.Equal(t, "taxi-1", waiting.ID)

	// Nor put down a microphone it no longer holds.
	require.NoError(t, store.Yield(t.Context(), "CYOW_GND", "console-a"))
	stolen, err := store.Claim(t.Context(), "CYOW_GND", "console-c", time.Minute)
	require.NoError(t, err)
	assert.False(t, stolen, "console-b still has it")
}

// A console that dies mid-drain leaves the queue behind, which is why the
// outcome stream can be acknowledged once a transmission is in line.
func TestWhatOneConsoleDidNotSayAnotherStillCan(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)
	require.NoError(t, store.Wait(t.Context(), queued("said", transmission.DutyRoutine, base)))
	require.NoError(t, store.Wait(t.Context(), queued("unsaid", transmission.DutyRoutine, base.Add(time.Second))))

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	first, found, err := store.Next(t.Context(), "CYOW_GND", "console-a")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "said", first.ID)
	require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", "console-a", first.ID))

	// console-a gives up the station with one transmission still unsaid.
	require.NoError(t, store.Yield(t.Context(), "CYOW_GND", "console-a"))
	require.NoError(t, err)

	taken, err := store.Claim(t.Context(), "CYOW_GND", "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, taken)
	assert.Equal(t, []string{"unsaid"}, drainOrder(t, store, "console-b"))
}

func TestAQueuedTransmissionNeedsAStationAndATime(t *testing.T) {
	store := airtimeStore(t)

	noStation := queued("taxi-1", transmission.DutyRoutine, time.Now())
	noStation.Station = ""
	assert.ErrorContains(t, store.Wait(t.Context(), noStation), "station")

	noTime := queued("taxi-1", transmission.DutyRoutine, time.Time{})
	assert.ErrorContains(t, store.Wait(t.Context(), noTime), "time")
}

func TestDutyFollowsTheTransmissionsCategory(t *testing.T) {
	assert.Equal(t, transmission.DutyImmediate, transmission.DutyOf(contract.CategorySafetyAlert))
	assert.Equal(t, transmission.DutyImmediate, transmission.DutyOf(contract.CategoryEmergencyAssistance))
	for _, ordinary := range []contract.TransmissionCategory{
		contract.CategoryAdvisory, contract.CategoryInstruction,
		contract.CategoryClearance, contract.CategorySayAgain,
	} {
		assert.Equal(t, transmission.DutyRoutine, transmission.DutyOf(ordinary), "category %q", ordinary)
	}
}

// Two consoles working one station can both produce an outcome for one world
// change, and the second may be offered after the first has been said and taken
// out of the queue. It must still be recognised as already said.
func TestATransmissionAlreadySaidIsNotSaidAgain(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	require.NoError(t, store.Wait(t.Context(), queued("handoff", transmission.DutyRoutine, base)))
	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	assert.Equal(t, []string{"handoff"}, drainOrder(t, store, "console-a"))

	// The other console offers the same outcome, after it has gone out.
	require.NoError(t, store.Wait(t.Context(), queued("handoff", transmission.DutyRoutine, base)))
	assert.Empty(t, drainOrder(t, store, "console-a"), "said once, whoever offers it")
}

// The said set remembers one transmission, not the station.
func TestRememberingOneTransmissionDoesNotSilenceTheRest(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	require.NoError(t, store.Wait(t.Context(), queued("first", transmission.DutyRoutine, base)))
	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	require.Equal(t, []string{"first"}, drainOrder(t, store, "console-a"))

	require.NoError(t, store.Wait(t.Context(), queued("first", transmission.DutyRoutine, base)))
	require.NoError(t, store.Wait(t.Context(), queued("second", transmission.DutyRoutine, base.Add(time.Second))))
	assert.Equal(t, []string{"second"}, drainOrder(t, store, "console-a"))
}

// The said set is per station: the same outcome ID on another frequency is a
// different transmission.
func TestWhatOneStationSaidDoesNotSilenceAnother(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	require.NoError(t, store.Wait(t.Context(), queued("shared", transmission.DutyRoutine, base)))
	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	require.Equal(t, []string{"shared"}, drainOrder(t, store, "console-a"))

	elsewhere := queued("shared", transmission.DutyRoutine, base)
	elsewhere.Station = "CYOW_TWR"
	require.NoError(t, store.Wait(t.Context(), elsewhere))

	taken, err := store.Claim(t.Context(), "CYOW_TWR", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, taken)
	waiting, found, err := store.Next(t.Context(), "CYOW_TWR", "console-a")
	require.NoError(t, err)
	require.True(t, found, "a different frequency has not said this")
	assert.Equal(t, "shared", waiting.ID)
}

// Instructions to real pilots go out ahead of routine work for the aircraft the
// console flies, whenever each was decided. A safety alert still goes first.
func TestARealPilotIsAnsweredAheadOfTheConsolesOwnAircraft(t *testing.T) {
	store := airtimeStore(t)
	base := time.Now().Truncate(time.Millisecond)

	require.NoError(t, store.Wait(t.Context(), queued("ai-1", transmission.DutySimulated, base)))
	require.NoError(t, store.Wait(t.Context(), queued("ai-2", transmission.DutySimulated, base.Add(time.Second))))
	require.NoError(t, store.Wait(t.Context(), queued("pilot", transmission.DutyRoutine, base.Add(2*time.Second))))
	require.NoError(t, store.Wait(t.Context(), queued("alert", transmission.DutyImmediate, base.Add(3*time.Second))))

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	assert.Equal(t, []string{"alert", "pilot", "ai-1", "ai-2"}, drainOrder(t, store, "console-a"))
}

// A console that restarts, or takes over, finds what was left unsaid by asking
// which stations have a line, whoever put it there.
func TestAStationIsListedWhileSomethingWaitsForIt(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewAirtimeStore(client, 0)
	lined := func() []string {
		t.Helper()
		stations, err := store.Lined(t.Context())
		require.NoError(t, err)
		return stations
	}
	assert.Empty(t, lined())

	base := time.Now().Truncate(time.Millisecond)
	require.NoError(t, store.Wait(t.Context(), queued("gnd-1", transmission.DutyRoutine, base)))
	tower := queued("twr-1", transmission.DutyRoutine, base)
	tower.Station = "CYOW_TWR"
	require.NoError(t, store.Wait(t.Context(), tower))
	assert.ElementsMatch(t, []string{"CYOW_GND", "CYOW_TWR"}, lined())

	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	require.Equal(t, []string{"gnd-1"}, drainOrder(t, store, "console-a"))
	assert.Equal(t, []string{"CYOW_TWR"}, lined(), "nothing is owed on Ground any more")

	// Nothing has been queued for Tower in longer than a queue is kept.
	index := client.Key("airtime-stations")
	require.NoError(t, client.Raw().ZAdd(t.Context(), index,
		scoredAt(time.Now().Add(-redisstore.DefaultAirtimeRetention-time.Minute), "CYOW_TWR")).Err())
	assert.Empty(t, lined())
	left, err := client.Raw().ZRange(t.Context(), index, 0, -1).Result()
	require.NoError(t, err)
	assert.Equal(t, []string{"CYOW_GND"}, left, "a station nobody hosts leaves the index")
}

// A place in line whose words are gone must not stop the ones behind it.
func TestAPlaceInLineWithNoWordsIsPassedOver(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewAirtimeStore(client, 0)
	base := time.Now().Truncate(time.Millisecond)
	require.NoError(t, store.Wait(t.Context(), queued("lost", transmission.DutyRoutine, base)))
	require.NoError(t, store.Wait(t.Context(), queued("kept", transmission.DutyRoutine, base.Add(time.Second))))
	bodies := client.Key("airtime-body", "CYOW_GND")
	require.NoError(t, client.Raw().HDel(t.Context(), bodies, "lost").Err())
	held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	_, found, err := store.Next(t.Context(), "CYOW_GND", "console-a")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Equal(t, []string{"kept"}, drainOrder(t, store, "console-a"))

	require.NoError(t, store.Wait(t.Context(), queued("torn", transmission.DutyRoutine, base)))
	require.NoError(t, client.Raw().HSet(t.Context(), bodies, "torn", "{").Err())
	require.NoError(t, store.Wait(t.Context(), forFlight("climb", "ai:1", transmission.DutySeparation, base)))
	require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", "console-a", "climb"))
	_, found, err = store.Next(t.Context(), "CYOW_GND", "console-a")
	require.Error(t, err, "words that cannot be read are reported, not said")
	assert.False(t, found)
}

func TestAMicrophoneIsTakenBySomebodySomewhereForAWhile(t *testing.T) {
	store := airtimeStore(t)
	for name, claim := range map[string]struct {
		station, consumer string
		lease             time.Duration
	}{
		"no station": {"", "console-a", time.Minute},
		"no console": {"CYOW_GND", " ", time.Minute},
		"no lease":   {"CYOW_GND", "console-a", 0},
	} {
		held, err := store.Claim(t.Context(), claim.station, claim.consumer, claim.lease)
		assert.Error(t, err, name)
		assert.False(t, held, name)
	}
	held, err := store.Claim(t.Context(), "CYOW_GND", "console-b", time.Minute)
	require.NoError(t, err)
	assert.True(t, held, "a refused claim holds nothing")
}

// forFlight is a queued transmission to one aircraft.
func forFlight(id, flightID string, duty transmission.Duty, decidedAt time.Time) transmission.Waiting {
	waiting := queued(id, duty, decidedAt)
	waiting.Decided.FlightID = flightID
	return waiting
}

// onEachRedis runs a check against the shared Redis and the one a standalone
// console carries.
func onEachRedis(t *testing.T, check func(t *testing.T, store *redisstore.AirtimeStore)) {
	t.Helper()
	t.Run("shared", func(t *testing.T) { check(t, airtimeStore(t)) })
	t.Run("standalone", func(t *testing.T) {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: redistest.Prefix(t)})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		check(t, redisstore.NewAirtimeStore(client, 0))
	})
}

// An instruction that keeps two aircraft apart goes after an alert and ahead of
// everything routine, whoever is flying. What its own aircraft was told before
// it is said just before it, so the pilot is never left with the older one; what
// was decided later stays behind.
func TestASeparationInstructionGoesAheadWithWhatItsAircraftIsOwed(t *testing.T) {
	onEachRedis(t, func(t *testing.T, store *redisstore.AirtimeStore) {
		base := time.Now().Truncate(time.Millisecond)
		at := func(seconds int) time.Time { return base.Add(time.Duration(seconds) * time.Second) }
		for _, waiting := range []transmission.Waiting{
			forFlight("pilot", "pilot", transmission.DutyRoutine, at(0)),
			forFlight("level", "ai:1", transmission.DutySimulated, at(1)),
			forFlight("other", "ai:2", transmission.DutySimulated, at(2)),
			forFlight("speed", "ai:1", transmission.DutySimulated, at(3)),
			forFlight("traffic", "ai:1", transmission.DutySimulatedAdvisory, at(4)),
			// Decided after the climb, and in line before it.
			forFlight("later", "ai:1", transmission.DutySimulated, at(20)),
			forFlight("climb", "ai:1", transmission.DutySeparation, at(10)),
			forFlight("alert", "ai:3", transmission.DutyImmediate, at(30)),
		} {
			require.NoError(t, store.Wait(t.Context(), waiting))
		}
		// Delivered again, it moves nothing.
		require.NoError(t, store.Wait(t.Context(), forFlight("climb", "ai:1", transmission.DutySeparation, at(40))))

		held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
		require.NoError(t, err)
		require.True(t, held)
		require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", "console-a", "alert"))
		first, found, err := store.Next(t.Context(), "CYOW_GND", "console-a")
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, transmission.DutySeparation, first.Duty, "said with the duty of what carried it")
		assert.Equal(t, []string{"level", "speed", "climb", "pilot", "other", "later", "traffic"}, drainOrder(t, store, "console-a"))
	})
}

// However many separation instructions there are, a clearance or a handoff is
// said after every four of them.
func TestSeparationInstructionsNeverShutOutRoutineCalls(t *testing.T) {
	onEachRedis(t, func(t *testing.T, store *redisstore.AirtimeStore) {
		base := time.Now().Truncate(time.Millisecond)
		require.NoError(t, store.Wait(t.Context(), forFlight("clearance", "ai:c", transmission.DutySimulated, base)))
		require.NoError(t, store.Wait(t.Context(), forFlight("handoff", "ai:h", transmission.DutySimulated, base.Add(time.Second))))
		held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
		require.NoError(t, err)
		require.True(t, held)

		// A new one joins every time one is said.
		var order []string
		for i := range 12 {
			id := fmt.Sprintf("climb-%02d", i)
			require.NoError(t, store.Wait(t.Context(), forFlight(id, "ai:"+id, transmission.DutySeparation, base.Add(time.Duration(i)*time.Second))))
			waiting, found, err := store.Next(t.Context(), "CYOW_GND", "console-a")
			require.NoError(t, err)
			require.True(t, found)
			order = append(order, waiting.ID)
			require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", "console-a", waiting.ID))
		}
		assert.Equal(t, []string{
			"climb-00", "climb-01", "climb-02", "climb-03", "clearance",
			"climb-04", "climb-05", "climb-06", "climb-07", "handoff",
			"climb-08", "climb-09",
		}, order)
	})
}

// What becomes of a transmission is settled once, by the console that holds the
// station, and the next console to hold it finds the very event to publish. Its
// aircraft is sent it once however often it is published.
func TestATransmissionInLineIsSettledOnce(t *testing.T) {
	check := func(t *testing.T, client *redisstore.Client) {
		store, streams := redisstore.NewAirtimeStore(client, 0), redisstore.NewStreams(client)
		now := time.Now().UTC().Truncate(time.Millisecond)
		settle := func(consumer, id string, fate transmission.Fate) (transmission.Settlement, bool) {
			t.Helper()
			envelope, err := event.New(id+":<"+string(fate)+">", event.TypePluginEgress, now, map[string]string{"by": consumer})
			require.NoError(t, err)
			settled, ours, err := store.Settle(t.Context(), "CYOW_GND", consumer, id,
				transmission.Settlement{Fate: fate, Stream: "went-out", Envelope: envelope})
			require.NoError(t, err)
			return settled, ours
		}
		refused := func(consumer, id string, fate transmission.Fate, why string) {
			t.Helper()
			_, ours := settle(consumer, id, fate)
			assert.False(t, ours, why)
		}
		publish := func(settled transmission.Settlement) bool {
			t.Helper()
			published, err := store.Publish(t.Context(), settled)
			require.NoError(t, err)
			return published
		}
		next := func(consumer string) transmission.Waiting {
			t.Helper()
			held, err := store.Claim(t.Context(), "CYOW_GND", consumer, time.Minute)
			require.NoError(t, err)
			require.True(t, held)
			waiting, found, err := store.Next(t.Context(), "CYOW_GND", consumer)
			require.NoError(t, err)
			require.True(t, found, "it is in line until it is finished with")
			return waiting
		}
		require.NoError(t, store.Wait(t.Context(), queued("first", transmission.DutyRoutine, now)))
		require.NoError(t, store.Wait(t.Context(), queued("second", transmission.DutyRoutine, now.Add(time.Second))))

		assert.Nil(t, next("console-a").Settled)
		refused("console-b", "first", transmission.FateSaid, "only the holder may")
		refused("console-a", "never queued", transmission.FateSaid, "nor what is not in line")
		first, ours := settle("console-a", "first", transmission.FateSaid)
		require.True(t, ours)
		refused("console-a", "first", transmission.FateUnsaid, "the pilot may have it")
		refused("console-a", "first", transmission.FateSaid, "and only once")
		require.NoError(t, store.Yield(t.Context(), "CYOW_GND", "console-a"))

		waiting := next("console-b")
		assert.Equal(t, "first", waiting.ID)
		require.NotNil(t, waiting.Settled)
		assert.Equal(t, first, *waiting.Settled)
		assert.True(t, publish(*waiting.Settled))
		assert.False(t, publish(first), "the console that settled it, going on after a pause")
		require.NoError(t, store.Spoken(t.Context(), "CYOW_GND", "console-b", "first"))

		waiting = next("console-b")
		assert.Equal(t, "second", waiting.ID)
		assert.Nil(t, waiting.Settled)
		second, ours := settle("console-b", "second", transmission.FateUnsaid)
		require.True(t, ours)
		refused("console-b", "second", transmission.FateSaid, "its role may have been told")
		assert.True(t, publish(second))

		want := []event.Envelope{first.Envelope, second.Envelope}
		require.NoError(t, streams.EnsureGroup(t.Context(), "went-out", "settle-test"))
		deliveries, err := streams.ReadNew(t.Context(), "went-out", "settle-test", "reader", 8, 50*time.Millisecond)
		require.NoError(t, err)
		var out, journalled []event.Envelope
		for _, delivery := range deliveries {
			out = append(out, delivery.Event)
		}
		assert.Equal(t, want, out)
		flow, err := streams.RecentFlow(t.Context(), 8)
		require.NoError(t, err)
		for _, record := range flow {
			assert.Equal(t, "went-out", record.Stream)
			journalled = append(journalled, record.Event)
		}
		assert.Equal(t, want, journalled, "and in the journal, as everything published is")
	}
	t.Run("shared", func(t *testing.T) { check(t, isolatedClient(t)) })
	t.Run("standalone", func(t *testing.T) {
		client, err := redisstore.Open(t.Context(), redisstore.Config{Prefix: redistest.Prefix(t)})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		check(t, client)
	})
}

// "Contact Tower" for an empty runway goes ahead of what others were owed, and never of
// an older call to its own aircraft: a pilot sent to Tower before a taxi was said would
// never hear the taxi. One already ahead of it keeps the place it had.
func TestACallAnEmptyRunwayWaitsForTakesItsOwnAircraftsCallsWithIt(t *testing.T) {
	onEachRedis(t, func(t *testing.T, store *redisstore.AirtimeStore) {
		base := time.Now().Truncate(time.Millisecond)
		at := func(seconds int) time.Time { return base.Add(time.Duration(seconds) * time.Second) }
		contact := forFlight("contact", "ai:1", transmission.DutySimulated, at(100))
		contact.QueuedAt, contact.Leads = at(20), true
		for _, waiting := range []transmission.Waiting{
			forFlight("first", "ai:1", transmission.DutySimulated, at(0)),
			forFlight("older", "ai:2", transmission.DutySimulated, at(10)),
			forFlight("other", "ai:3", transmission.DutySimulated, at(30)),
			forFlight("taxi", "ai:1", transmission.DutySimulated, at(40)),
			forFlight("pilot", "pilot", transmission.DutyRoutine, at(90)),
			contact,
		} {
			require.NoError(t, store.Wait(t.Context(), waiting))
		}
		held, err := store.Claim(t.Context(), "CYOW_GND", "console-a", time.Minute)
		require.NoError(t, err)
		require.True(t, held)
		assert.Equal(t, []string{"pilot", "first", "older", "taxi", "contact", "other"}, drainOrder(t, store, "console-a"))
	})
}
