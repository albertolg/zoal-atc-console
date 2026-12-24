package runtime_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// redisClients returns two connections to one namespace, so a test can prove
// that two console instances see the same committed state rather than each
// other's process memory.
func redisClients(t *testing.T) (*redisstore.Client, *redisstore.Client) {
	t.Helper()
	prefix := redistest.Prefix(t)
	open := func() *redisstore.Client {
		client, err := redisstore.Open(context.Background(), redisstore.Config{
			Addr: redistest.Addr(), Prefix: prefix,
		})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		return client
	}
	return open(), open()
}

func radioCheckInput() contract.Input {
	return contract.Input{
		EventID: "turn-1", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: 121900000},
		Station:    contract.StationView{ID: "ground", Role: contract.RoleGround, FrequencyHz: 121900000},
		Transcript: &contract.Transcript{Text: "radio check", TurnID: "turn-1"},
	}
}
