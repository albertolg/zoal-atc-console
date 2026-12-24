package model_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/web/model"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func sharedStreams(t *testing.T) *redisstore.Streams {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStreams(client)
}

func operator(t *testing.T) *model.Operator {
	t.Helper()
	return &model.Operator{Streams: sharedStreams(t), Instance: "console-1", Started: time.Now()}
}

func TestMetricsReportQueueDepthAndWhoIsBehind(t *testing.T) {
	streams := sharedStreams(t)
	envelope, err := event.New("input-1", event.TypeControllerInput, time.Now(),
		map[string]string{"text": "radio check"})
	require.NoError(t, err)
	_, err = streams.Publish(t.Context(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)
	require.NoError(t, streams.EnsureGroup(t.Context(),
		atcruntime.ControllerInputStream(contract.RoleGround),
		atcruntime.ControllerConsumerGroup(contract.RoleGround)))

	ops := &model.Operator{Streams: streams, Started: time.Now().Add(-90 * time.Second),
		Components: []string{"controllers"}, Roles: func() []contract.Role { return []contract.Role{contract.RoleGround} }}
	body := view.Prometheus(ops.Metrics(t.Context()))

	assert.Contains(t, body, "atc_console_up 1")
	assert.Contains(t, body, "atc_console_uptime_seconds 90")
	assert.Contains(t, body, "atc_stream_readable 1")
	assert.Contains(t, body, `atc_component_hosted{component="controllers"} 1`)
	assert.Contains(t, body, `atc_component_hosted{component="controller-ground"} 1`)
	assert.Contains(t, body, `atc_stream_entries{stream="controller-input-ground"} 1`)
	assert.Contains(t, body, `atc_stream_lag{stream="controller-input-ground",group="controller-workers-ground"} 1`,
		"one input nobody has read yet")
}

// The one an operator alerts on is reported even when it is zero: a stream that
// is empty because the console is keeping up and one that is empty because
// nothing is watching look identical from a missing metric.
func TestDeadLettersAreReportedAtZero(t *testing.T) {
	body := view.Prometheus(operator(t).Metrics(t.Context()))
	assert.Contains(t, body, `atc_dead_letter_entries{stream="routing-dead-letter"} 0`)
	assert.Contains(t, body, `atc_dead_letter_entries{stream="controller-dead-letter-tower"} 0`)
}

func TestAFailingComponentShowsInTheMetrics(t *testing.T) {
	ops := operator(t)
	ops.Failing = func() map[string]model.Failing {
		return map[string]model.Failing{"surveillance": {Reason: "consumer group is gone", Runs: 4}}
	}
	assert.Contains(t, view.Prometheus(ops.Metrics(t.Context())),
		`atc_component_failing{component="surveillance"} 4`)
}

// Every stream in the system, not only the ones this instance reads: a queue
// nobody on this console is taking work from is exactly where a fleet's work
// goes missing.
func TestEveryControllerStreamIsKnown(t *testing.T) {
	known := model.KnownStreams()
	for _, role := range contract.Roles {
		assert.True(t, slices.Contains(known, atcruntime.ControllerInputStream(role)), role)
		assert.True(t, slices.Contains(known, atcruntime.ControllerPilotStream(role)), role)
		assert.True(t, slices.Contains(known, atcruntime.ControllerOutcomeStream(role)), role)
		assert.True(t, slices.Contains(known, atcruntime.ControllerDeadLetterStream(role)), role)
	}
	for _, stream := range model.DeadLetterStreams() {
		assert.True(t, slices.Contains(known, stream), "%s is not measured at all", stream)
	}
}

// The metric says how many were refused. This is what they were, which is the
// half an operator can act on.
func TestDeadLettersAreShownNewestFirstWithTheirReason(t *testing.T) {
	ops := operator(t)
	streams := ops.Streams.(*redisstore.Streams)
	for i, reason := range []string{"audio: blob not found", "decode controller input"} {
		payload := map[string]any{
			"entry_id": "1-0", "event_id": "turn-1", "event_type": "stt.completed", "reason": reason,
		}
		envelope, err := event.New(fmt.Sprintf("turn-%d:dead-letter", i),
			event.TypeDeadLetter, time.Now().Add(time.Duration(i)*time.Second), payload)
		require.NoError(t, err)
		envelope.CausationID = "turn-1"
		_, err = streams.Publish(t.Context(), turn.DeadLetterStream, envelope)
		require.NoError(t, err)
	}

	refused, err := ops.DeadLetters(t.Context(), 0)
	require.NoError(t, err)
	require.Len(t, refused.Refused, 2)
	assert.Equal(t, turn.DeadLetterStream, refused.Refused[0].Stream)
	assert.Equal(t, "turn-1", refused.Refused[0].CausationID,
		"which message this was refused for, so it can be found")
	assert.Contains(t, string(refused.Refused[0].Payload), "decode controller input",
		"newest first, and the refusing worker's own shape passed through whole")
	assert.Contains(t, refused.Streams, turn.DeadLetterStream)
}

// A console with nothing refused says so rather than saying nothing.
func TestNothingRefusedIsAnEmptyListRatherThanNull(t *testing.T) {
	refused, err := operator(t).DeadLetters(t.Context(), 0)
	require.NoError(t, err)
	assert.NotNil(t, refused.Refused)
	assert.Empty(t, refused.Refused)
}

// A pilot keys up once and the console publishes to five streams. The question
// an operator asks afterwards is about the turn, not about any of them.
func TestATurnIsFollowedAcrossEveryStreamItCrossed(t *testing.T) {
	ops := operator(t)
	streams := ops.Streams.(*redisstore.Streams)
	start := time.Now().UTC()

	ready, err := event.New("turn-7:stt-completed", event.TypeTurnCompleted, start, map[string]string{"turn": "7"})
	require.NoError(t, err)
	ready.CorrelationID = "turn-7"
	_, err = streams.Publish(t.Context(), turn.CompletedStream, ready)
	require.NoError(t, err)

	said, err := event.New("turn-7:stt-completed", event.TypeTurnCompleted,
		start.Add(2*time.Second), map[string]string{"text": "ground, november one two three"})
	require.NoError(t, err)
	said.Trace(ready)
	_, err = streams.Publish(t.Context(), turn.CompletedStream, said)
	require.NoError(t, err)

	decided, err := event.New("turn-7:outcome", event.TypeControllerOutcome,
		start.Add(3*time.Second), map[string]string{"role": "ground"})
	require.NoError(t, err)
	decided.Trace(said)
	_, err = streams.Publish(t.Context(),
		atcruntime.ControllerOutcomeStream(contract.RoleGround), decided)
	require.NoError(t, err)

	// Something else entirely, happening at the same time on the same console.
	other, err := event.New("turn-9:stt-completed", event.TypeTurnCompleted, start, map[string]string{"turn": "9"})
	require.NoError(t, err)
	other.CorrelationID = "turn-9"
	_, err = streams.Publish(t.Context(), turn.CompletedStream, other)
	require.NoError(t, err)

	trace, err := ops.Trace(t.Context(), "turn-7", 0)
	require.NoError(t, err)
	assert.Equal(t, "turn-7", trace.ID)
	require.Len(t, trace.Hops, 3, "the turn's own three hops, and not the other pilot's")
	assert.Equal(t, turn.CompletedStream, trace.Hops[0].Stream, "oldest first: the turn starts where it started")
	assert.Equal(t, turn.CompletedStream, trace.Hops[1].Stream)
	assert.Equal(t, atcruntime.ControllerOutcomeStream(contract.RoleGround), trace.Hops[2].Stream)
	assert.Equal(t, "turn-7:stt-completed", trace.Hops[2].CausationID,
		"each hop still names the message it was handed")
	assert.Equal(t, "3s", trace.Elapsed, "how long the pilot waited, which is the usual question")
}

// The chain is only worth having if it is not built by hand at every hop. This
// is the rule the workers use, checked once here.
func TestAHopKeepsTheTurnAndNamesItsOwnParent(t *testing.T) {
	first, err := event.New("turn-1:stt-completed", event.TypeTurnCompleted, time.Now(), map[string]string{})
	require.NoError(t, err)
	first.CorrelationID = "turn-1"

	second, err := event.New("turn-1:stt-completed", event.TypeTurnCompleted, time.Now(), map[string]string{})
	require.NoError(t, err)
	second.Trace(first)
	third, err := event.New("turn-1:outcome", event.TypeControllerOutcome, time.Now(), map[string]string{})
	require.NoError(t, err)
	third.Trace(second)

	assert.Equal(t, "turn-1", third.CorrelationID, "six hops later it is still the same turn")
	assert.Equal(t, "turn-1:stt-completed", third.CausationID, "and still the immediate parent")
}

// A message that started a chain has no correlation of its own, so it becomes
// one. Otherwise a timer firing or an aircraft moving produces work nothing can
// be traced back to.
func TestAnEventWithNoChainBecomesTheStartOfOne(t *testing.T) {
	fired, err := event.New("timer-1", event.TypeControllerInput, time.Now(), map[string]string{})
	require.NoError(t, err)

	woke, err := event.New("timer-1:outcome", event.TypeControllerOutcome, time.Now(), map[string]string{})
	require.NoError(t, err)
	woke.Trace(fired)
	assert.Equal(t, "timer-1", woke.CorrelationID)
	assert.Equal(t, "timer-1", woke.CausationID)
}

// Asking about a turn the journal no longer holds is an empty answer, not a
// partial chain presented as a whole one.
func TestATurnThatIsNotThereIsNoHopsRatherThanAnError(t *testing.T) {
	trace, err := operator(t).Trace(t.Context(), "turn-404", 0)
	require.NoError(t, err)
	assert.NotNil(t, trace.Hops)
	assert.Empty(t, trace.Hops)
}

// The gateway is the one leg that is not a stream hop: the egress envelope goes
// to a socket. It still carries the turn, so what the pilot heard is in the
// same trace as what they said.
func TestWhatWentBackOnTheRadioIsInTheSameTrace(t *testing.T) {
	ops := operator(t)
	streams := ops.Streams.(*redisstore.Streams)
	spoke, err := event.New("turn-3:stt-completed", event.TypeTurnCompleted, time.Now(), map[string]string{})
	require.NoError(t, err)
	spoke.CorrelationID = "turn-3"
	_, err = streams.Publish(t.Context(), turn.CompletedStream, spoke)
	require.NoError(t, err)

	back, err := event.New("turn-3:egress", event.TypePluginEgress, time.Now().Add(time.Second),
		map[string]string{"text": "taxi runway two five via alpha"})
	require.NoError(t, err)
	back.Trace(spoke)
	_, err = streams.Publish(t.Context(), gateway.EgressStream("flight-1"), back)
	require.NoError(t, err)

	trace, err := ops.Trace(t.Context(), "turn-3", 0)
	require.NoError(t, err)
	require.NotEmpty(t, trace.Hops)
	assert.Contains(t, string(trace.Hops[len(trace.Hops)-1].Payload), "taxi runway two five via alpha")
}

// A console is ready while its aircraft leg can take aircraft, and degraded,
// though still ready, while a component is restarting.
func TestHealthSaysWhetherTheConsoleIsWhole(t *testing.T) {
	ops := &model.Operator{Instance: "console-1"}
	assert.Equal(t, model.Health{Status: "ready", Instance: "console-1", Ready: true}, ops.Health())

	ops.Failing = func() map[string]model.Failing { return map[string]model.Failing{"routing": {Runs: 2}} }
	health := ops.Health()
	assert.Equal(t, "degraded", health.Status)
	assert.True(t, health.Ready, "restarting is not refusing pilots")

	ops.AircraftReady = func() bool { return false }
	assert.False(t, ops.Health().Ready, "a gateway that cannot see shared state refuses new aircraft")
}
