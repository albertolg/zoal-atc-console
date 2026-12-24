package weather_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/weather"
)

var errAway = errors.New("redis is away")

// shelf is a store that keeps what it is given, or refuses it.
type shelf struct {
	down error
	kept []contract.Observation
}

func (s *shelf) Record(_ context.Context, observation contract.Observation) (bool, error) {
	if s.down != nil {
		return false, s.down
	}
	s.kept = append(s.kept, observation)
	return true, nil
}

// ledger remembers what was published and acknowledged, and refuses to publish
// while down.
type ledger struct {
	event.Stream
	down      error
	published map[string][]event.Envelope
	acked     []string
}

func (l *ledger) Publish(_ context.Context, stream string, envelope event.Envelope) (string, error) {
	if l.down != nil {
		return "", l.down
	}
	if l.published == nil {
		l.published = map[string][]event.Envelope{}
	}
	l.published[stream] = append(l.published[stream], envelope)
	return "1-0", nil
}

func (l *ledger) Ack(_ context.Context, _, _ string, entries ...string) error {
	l.acked = append(l.acked, entries...)
	return nil
}

func process(t *testing.T, store weather.Store, stream event.Stream, envelope event.Envelope) error {
	t.Helper()
	worker, err := weather.NewWorker(store, stream, weather.WorkerConfig{
		Consumer: "test", Now: func() time.Time { return issued },
	}, quiet())
	require.NoError(t, err)
	return worker.Process(t.Context(), event.Delivery{EntryID: "7-0", Event: envelope})
}

func weatherEnvelope(t *testing.T, report gateway.WeatherReport) event.Envelope {
	t.Helper()
	envelope, err := event.New("weather-1", event.TypeWeatherReported, issued, report)
	require.NoError(t, err)
	return envelope
}

// A report nobody can read is set aside with its reason and let go, so that the
// reports behind it are still read.
func TestAReportThatCanNeverBeReadIsSetAside(t *testing.T) {
	good := weatherEnvelope(t, gateway.WeatherReport{Text: "CYOW 271800Z 20014KT"})
	foreign, newer, malformed, anonymous := good, good, good, good
	foreign.Type = event.TypeControllerGuidance
	newer.SchemaVersion = event.SchemaVersionV1 + 1
	malformed.Payload = json.RawMessage(`{"text":7}`)
	anonymous.ID, anonymous.Type, anonymous.OccurredAt = "", event.TypeControllerGuidance, time.Time{}

	for name, test := range map[string]struct {
		envelope event.Envelope
		id       string
	}{
		"another kind of event":        {foreign, "weather-1:weather-dead-letter"},
		"a newer console's schema":     {newer, "weather-1:weather-dead-letter"},
		"a payload that is not one":    {malformed, "weather-1:weather-dead-letter"},
		"an event with no name or age": {anonymous, "entry-7-0:weather-dead-letter"},
	} {
		t.Run(name, func(t *testing.T) {
			store, stream := &shelf{}, &ledger{}
			require.NoError(t, process(t, store, stream, test.envelope))
			assert.Empty(t, store.kept)
			assert.Equal(t, []string{"7-0"}, stream.acked)

			require.Len(t, stream.published[weather.DeadLetterStream], 1)
			dead := stream.published[weather.DeadLetterStream][0]
			assert.Equal(t, event.TypeDeadLetter, dead.Type)
			assert.Equal(t, test.id, dead.ID)
			assert.Equal(t, issued, dead.OccurredAt)
			assert.Equal(t, test.envelope.ID, dead.CausationID)
			var why map[string]string
			require.NoError(t, json.Unmarshal(dead.Payload, &why))
			assert.Equal(t, "7-0", why["entry_id"])
			assert.NotEmpty(t, why["reason"])
		})
	}
}

// An unacknowledged report is read again. One acknowledged while Redis was away
// is weather nobody has.
func TestAReportIsNotLetGoWhileItCannotBeKept(t *testing.T) {
	good := weatherEnvelope(t, gateway.WeatherReport{ReportedAt: issued, Text: "CYOW 271800Z 20014KT"})

	stream := &ledger{}
	require.ErrorIs(t, process(t, &shelf{down: errAway}, stream, good), errAway)
	assert.Empty(t, stream.acked)
	assert.Empty(t, stream.published, "a store that is away is not a bad report")

	unreadable := good
	unreadable.Payload = json.RawMessage(`{"text":7}`)
	stream = &ledger{down: errAway}
	require.ErrorIs(t, process(t, &shelf{}, stream, unreadable), errAway)
	assert.Empty(t, stream.acked, "nor is one let go before it is set aside")
}

// Freshness decides which report stands, so one whose age nobody knows is not
// kept at all.
func TestAnObservationWithNoTimeIsNotKept(t *testing.T) {
	store, stream := &shelf{}, &ledger{}
	require.NoError(t, process(t, store, stream, weatherEnvelope(t, gateway.WeatherReport{
		Text: "CYYZ 26013KT 15SM A2987\nCYOW 271800Z 20014KT 15SM A2981",
	})))
	require.Len(t, store.kept, 1)
	assert.Equal(t, "CYOW", store.kept[0].Station)
	assert.Equal(t, issued, store.kept[0].ObservedAt, "placed by the console's clock when the report has none")
	assert.Equal(t, []string{"7-0"}, stream.acked)
}

func TestAWorkerMissingAPortIsRefused(t *testing.T) {
	config := weather.WorkerConfig{Consumer: "test"}
	for name, build := range map[string]func() (*weather.Worker, error){
		"store":  func() (*weather.Worker, error) { return weather.NewWorker(nil, &ledger{}, config, nil) },
		"stream": func() (*weather.Worker, error) { return weather.NewWorker(&shelf{}, nil, config, nil) },
		"consumer": func() (*weather.Worker, error) {
			return weather.NewWorker(&shelf{}, &ledger{}, weather.WorkerConfig{Consumer: " "}, nil)
		},
	} {
		worker, err := build()
		require.Error(t, err, name)
		assert.Nil(t, worker, name)
	}
}
