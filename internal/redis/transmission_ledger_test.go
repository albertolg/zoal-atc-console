package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// The aircraft acknowledges by generation and knows nothing else, so whichever
// console hears it has to find the whole transmission by flight and generation.
func TestAnAcknowledgementFindsTheTransmissionItIsFor(t *testing.T) {
	first, second := redisClients(t)
	sender, receiver := redisstore.NewTransmissionLedgerStore(first, 0), redisstore.NewTransmissionLedgerStore(second, 0)
	at := time.Now().UTC().Truncate(time.Millisecond)
	record := func(flight string, generation uint64, id string) transmission.Record {
		return transmission.Record{
			FlightID: flight, Generation: generation, TransmissionID: id, Role: contract.RoleGround,
			Station:  contract.StationView{ID: "CYOW_GND", Role: contract.RoleGround, FrequencyHz: 121900000},
			QueuedAt: at, TurnID: "turn-" + id, Readback: true,
		}
	}
	for _, sent := range []transmission.Record{record("flight-1", 1, "a"), record("flight-1", 2, "b"), record("flight-2", 1, "c")} {
		require.NoError(t, sender.Queued(t.Context(), sent))
	}

	got, found, err := receiver.Sent(t.Context(), "flight-1", 2)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, record("flight-1", 2, "b"), got)

	_, found, err = receiver.Sent(t.Context(), "flight-2", 2)
	require.NoError(t, err)
	assert.False(t, found, "a generation is one flight's")

	left, err := first.Raw().PTTL(t.Context(), first.Key("transmission-sent", "flight-1", "2")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 5*time.Minute, "a long transmission is still acknowledged")
	assert.LessOrEqual(t, left, 10*time.Minute, "and one never acknowledged is forgotten")
}

// An aircraft answers with the number of the question alone. The answer goes
// back to the position that asked it, and to no other question of that flight.
func TestAnAircraftsAnswerFindsWhoAsked(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewAircraftQueryStore(client)
	asked := transmission.QueryRecord{
		FlightID: "flight-1", QueryID: 9, CallID: "call-1", Role: contract.RoleApproach,
		Station: contract.StationView{ID: "CYOW_APP", Role: contract.RoleApproach, FrequencyHz: 127700000},
		TurnID:  "turn-1", AskedAt: time.Now().UTC().Truncate(time.Millisecond),
	}
	require.NoError(t, store.Asked(t.Context(), asked))

	got, found, err := store.Answered(t.Context(), "flight-1", 9)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, asked, got)
	for flight, query := range map[string]uint64{"flight-1": 8, "flight-2": 9} {
		_, found, err = store.Answered(t.Context(), flight, query)
		require.NoError(t, err)
		assert.False(t, found, "%s was not asked %d", flight, query)
	}
	left, err := client.Raw().PTTL(t.Context(), client.Key("aircraft-query", "flight-1", "9")).Result()
	require.NoError(t, err)
	assert.Positive(t, left, "a question never answered lapses")
}
