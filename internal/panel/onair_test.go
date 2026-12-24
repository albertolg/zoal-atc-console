package panel_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A real pilot's typed or pressed call is a transmission, and holds the
// channel while the cockpit says it (#1143), as a push-to-talk does: nobody,
// the controller answering included, talks over it. An AI pilot claims its
// own when it presses, so nothing is claimed here for one.
func TestARealPilotsCallHoldsTheChannel(t *testing.T) {
	for _, tc := range []struct {
		name, flight, action string
		args                 map[string]any
		held                 bool
	}{
		{"typed", "flight-1", "submit_text", map[string]any{"text": "Ottawa Ground, request taxi"}, true},
		{"pressed", "flight-1", "pilot_call", map[string]any{"key": "taxi_departure", "sentence": "Ottawa Ground, request taxi"}, true},
		{"by datalink", "flight-1", "pilot_call", map[string]any{"key": "pdc", "sentence": "request clearance", "datalink": true}, false},
		{"an AI pilot's", "ai:op:JZA450:1", "pilot_call", map[string]any{"key": "taxi_departure", "sentence": "request taxi"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })
			occupancy := redisstore.NewOccupancyStore(client)
			worker, err := panel.NewWorker(redisstore.NewTurnOrderStore(client), redisstore.NewStreams(client),
				panel.WorkerConfig{Consumer: "test", Occupancy: occupancy}, quiet())
			require.NoError(t, err)
			f := &facility{streams: redisstore.NewStreams(client), worker: worker}

			now := time.Now().UTC()
			require.NoError(t, occupancy.Occupy(t.Context(), 121900000, frequency.Site{}, frequency.ReadbackHolder(tc.flight), now.Add(time.Minute)))
			payload, err := json.Marshal(tc.args)
			require.NoError(t, err)
			answer := f.ask(t, gateway.PanelRequest{FlightID: tc.flight, RequestID: 1, Action: tc.action,
				Payload: payload, Radio: radioOn(121900000), At: now})
			require.True(t, answer.OK, "%s", answer.Error)

			quiet, err := occupancy.QuietFrom(t.Context(), 121900000, frequency.Site{}, now, frequency.ReadbackHolder(tc.flight))
			require.NoError(t, err)
			assert.Equal(t, tc.held, quiet.After(now.Add(time.Second)), "the channel held while the call is said")
			window, err := occupancy.QuietFrom(t.Context(), 121900000, frequency.Site{}, now, frequency.PilotHolder(tc.flight))
			require.NoError(t, err)
			assert.Equal(t, !tc.held, window.After(now.Add(time.Minute)), "its readback window used by the call")
		})
	}
}

// A channel is one number and many radios. A call at Ottawa holds 121.9 for the
// aircraft in range of it, and not for one tuned to 121.9 at Memphis.
func TestACallHoldsTheChannelOnlyWhereItIsHeard(t *testing.T) {
	ottawa := atTheGate()
	ottawa.record.Ownship.LatitudeDeg, ottawa.record.Ownship.LongitudeDeg = 45.322, -75.667
	f := newFacility(t, panel.WorkerConfig{})
	occupancy := redisstore.NewOccupancyStore(f.redis)
	f.refuse(t, panel.WorkerConfig{Occupancy: occupancy, Flights: ottawa}, nil)

	now := time.Now().UTC()
	require.True(t, f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionSubmitText, At: now,
		Radio: radioOn(121900000), Payload: json.RawMessage(`{"text":"Ottawa Ground, request taxi"}`)}).OK)
	for name, tc := range map[string]struct {
		at   geo.Point
		held bool
	}{
		"across the field": {geo.Point{LatitudeDeg: 45.32, LongitudeDeg: -75.65}, true},
		"at Memphis":       {geo.Point{LatitudeDeg: 35.04, LongitudeDeg: -89.98}, false},
	} {
		free, err := occupancy.QuietFrom(t.Context(), 121900000, frequency.FieldSite(tc.at), now)
		require.NoError(t, err)
		assert.Equal(t, tc.held, free.After(now), name)
	}
}
