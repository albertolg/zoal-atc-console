package controller_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
)

func operated(operator *webmodel.Operator) http.Handler {
	return web.New(web.Router{Operator: operator}, nil)
}

// streams is shared state holding one turn, and what was asked of it.
type streams struct {
	hops   []event.FlowRecord
	limits []int64
	turn   string
	scan   int64
}

func (s *streams) Stats(context.Context, ...string) ([]redisstore.StreamStat, error) { return nil, nil }

func (s *streams) Tail(_ context.Context, _ string, count int64) ([]event.Delivery, error) {
	s.limits = append(s.limits, count)
	return nil, nil
}

func (s *streams) TraceFlow(_ context.Context, correlation string, scan int64) ([]event.FlowRecord, error) {
	s.turn, s.scan = correlation, scan
	return s.hops, nil
}

// hung is shared state that accepts a question and never answers it.
type hung struct{}

func (*hung) Stats(ctx context.Context, _ ...string) ([]redisstore.StreamStat, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (*hung) Tail(ctx context.Context, _ string, _ int64) ([]event.Delivery, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (*hung) TraceFlow(ctx context.Context, _ string, _ int64) ([]event.FlowRecord, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestATraceIsTheTurnAskedForHopByHop(t *testing.T) {
	first, second := entry(t, "1-0", event.TypeTurnCompleted), entry(t, "2-0", event.TypeControllerInput)
	second.Event.OccurredAt = first.Event.OccurredAt.Add(1500 * time.Millisecond)
	shared := &streams{hops: []event.FlowRecord{first, second}}
	answer := get(t, operated(&webmodel.Operator{Streams: shared}), "/v1/trace?id=turn-1&scan=500")
	require.Equal(t, http.StatusOK, answer.Code)
	assert.Equal(t, "turn-1", shared.turn)
	assert.Equal(t, int64(500), shared.scan)

	var trace webmodel.Trace
	require.NoError(t, json.Unmarshal(answer.Body.Bytes(), &trace))
	require.Len(t, trace.Hops, 2)
	assert.Equal(t, "1-0", trace.Hops[0].EntryID)
	assert.Equal(t, "2-0", trace.Hops[1].EntryID)
	assert.Equal(t, "1.5s", trace.Elapsed)
}

func TestATraceOfNothingAsksNothingOfSharedState(t *testing.T) {
	shared := &streams{turn: "not asked"}
	answer := get(t, operated(&webmodel.Operator{Streams: shared}), "/v1/trace?id=")
	assert.Equal(t, http.StatusBadRequest, answer.Code)
	assert.Contains(t, answer.Body.String(), "/v1/trace?id=", "it says how to ask")
	assert.Equal(t, "not asked", shared.turn)
}

// The limit is the reader's up to a bound, and one that is no number is the
// default rather than an error.
func TestHowManyRefusalsAreReadIsTheOperatorsToSay(t *testing.T) {
	for query, want := range map[string]int64{
		"?limit=5":       5,
		"":               webmodel.DefaultDeadLetters,
		"?limit=lots":    webmodel.DefaultDeadLetters,
		"?limit=-1":      webmodel.DefaultDeadLetters,
		"?limit=1000000": webmodel.MaxDeadLetters,
	} {
		shared := &streams{}
		answer := get(t, operated(&webmodel.Operator{Streams: shared}), "/v1/dead-letters"+query)
		assert.Equal(t, http.StatusOK, answer.Code, query)
		require.NotEmpty(t, shared.limits, query)
		for _, limit := range shared.limits {
			assert.Equal(t, want, limit, query)
		}
	}
}

// An operator asks these when something is wrong, which is when shared state
// may hang. Each gives up in seconds, and metrics still say what they know.
func TestSharedStateThatHangsDoesNotHangTheOperator(t *testing.T) {
	for path, want := range map[string]struct {
		status int
		body   string
	}{
		"/metrics":            {http.StatusOK, "atc_stream_readable 0\n"},
		"/v1/dead-letters":    {http.StatusServiceUnavailable, "shared state is unreachable\n"},
		"/v1/trace?id=turn-1": {http.StatusServiceUnavailable, "shared state is unreachable\n"},
	} {
		synctest.Test(t, func(t *testing.T) {
			asked := time.Now()
			answer := get(t, operated(&webmodel.Operator{Streams: &hung{}}), path)
			assert.Equal(t, want.status, answer.Code, path)
			assert.Contains(t, answer.Body.String(), want.body, path)
			assert.LessOrEqual(t, time.Since(asked), 10*time.Second, path)
		})
	}
}

// A console restarting one worker still flies its pilots, so a load balancer
// goes on sending them; one that cannot take an aircraft must be passed over.
func TestOnlyAConsoleThatCannotTakeAnAircraftIsPassedOver(t *testing.T) {
	failing := func() map[string]webmodel.Failing {
		return map[string]webmodel.Failing{"weather": {Reason: "boom", Runs: 4}}
	}
	for name, c := range map[string]struct {
		operator webmodel.Operator
		status   int
		says     string
	}{
		"whole":                {webmodel.Operator{}, http.StatusOK, "ready"},
		"a worker restarting":  {webmodel.Operator{Failing: failing}, http.StatusOK, "degraded"},
		"no aircraft accepted": {webmodel.Operator{AircraftReady: func() bool { return false }}, http.StatusServiceUnavailable, "degraded"},
	} {
		answer := get(t, operated(&c.operator), "/healthz")
		assert.Equal(t, c.status, answer.Code, name)
		var health webmodel.Health
		require.NoError(t, json.Unmarshal(answer.Body.Bytes(), &health), name)
		assert.Equal(t, c.says, health.Status, name)
	}
}

func TestTheControllersHostedAreNamed(t *testing.T) {
	answer := get(t, operated(&webmodel.Operator{Roles: func() []contract.Role {
		return []contract.Role{contract.RoleGround, contract.RoleTower}
	}}), "/v1/controllers")
	assert.Equal(t, http.StatusOK, answer.Code)
	assert.JSONEq(t, `{"controllers":["ground","tower"]}`, answer.Body.String())
}
