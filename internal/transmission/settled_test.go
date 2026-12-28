package transmission_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// stopping is an arbiter whose console stops, while stopped is set, before it
// takes what it has dealt with out of the line, or while unpublished is set,
// before it publishes what it has settled.
type stopping struct {
	*redisstore.AirtimeStore
	stopped, unpublished bool
}

func (s *stopping) Publish(ctx context.Context, settlement transmission.Settlement) (bool, error) {
	if s.unpublished {
		return false, errDown
	}
	return s.AirtimeStore.Publish(ctx, settlement)
}

func (s *stopping) Spoken(ctx context.Context, station, consumer, id string) error {
	if s.stopped {
		return errDown
	}
	return s.AirtimeStore.Spoken(ctx, station, consumer, id)
}

// A call the pilot has been sent is said, whatever has changed by the time
// another console finds it still in line. Told it was unsaid, its controller
// would decide again about words the pilot has heard.
func TestACallSentBeforeAConsoleStopsIsNeverReportedUnsaid(t *testing.T) {
	for name, change := range map[string]func(at *time.Time, on *flight.Record){
		"its words are out of date":  func(at *time.Time, _ *flight.Record) { *at = at.Add(8 * time.Second) },
		"the pilot has changed over": func(_ *time.Time, on *flight.Record) { on.ActiveFrequencyHz = 118_800_000 },
		"nothing has changed":        func(*time.Time, *flight.Record) {},
	} {
		t.Run(name, func(t *testing.T) {
			at := time.Now().UTC().Truncate(time.Millisecond)
			on := &aFrequency{records: []flight.Record{tunedIn(at, airtimeFlight, airtimeChannel)}}
			var line *stopping
			f, _ := tapped(t, on, func(cfg *transmission.WorkerConfig) {
				line = &stopping{AirtimeStore: cfg.Arbiter.(*tappedLine).AirtimeStore, stopped: true}
				cfg.Arbiter, cfg.Now = line, func() time.Time { return at }
			})
			vector := saying("vector", "TEST123, turn left heading one two zero.")
			vector.Transmission.StaleAt = at.Add(5 * time.Second)
			stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
			require.ErrorIs(t, f.worker.Process(t.Context(), stream, decided(t, "vector", airtimeFlight, at, vector)), errDown)

			line.stopped = false
			change(&at, &on.records[0])
			require.NoError(t, f.worker.Process(t.Context(), stream, decided(t, "next", "ai:nobody", at, saying("next", "next"))))
			assert.Equal(t, []string{"TEST123, turn left heading one two zero."}, f.spoken(), "said, and once")
			assert.Empty(t, told(t, f.streams, airtimeFlight), "and never called unsaid")
			_, waiting, err := f.airtime.Next(t.Context(), airtimeStation, "console-a")
			require.NoError(t, err)
			assert.False(t, waiting, "nothing is left in line")
		})
	}
}

// A call its controller has been told went unsaid is never said afterwards: by
// then the controller may have decided something else.
func TestACallReportedUnsaidIsNeverSaid(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Millisecond)
	away := tunedIn(at, airtimeFlight, 118_800_000)
	on := &aFrequency{records: []flight.Record{away}}
	var line *stopping
	f, _ := tapped(t, on, func(cfg *transmission.WorkerConfig) {
		line = &stopping{AirtimeStore: cfg.Arbiter.(*tappedLine).AirtimeStore, stopped: true}
		cfg.Arbiter = line
	})
	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	require.ErrorIs(t, f.worker.Process(t.Context(), stream,
		decided(t, "taxi", airtimeFlight, at, saying("taxi", "TEST123, taxi via Alpha."))), errDown)

	line.stopped = false
	on.records[0].ActiveFrequencyHz = airtimeChannel
	require.NoError(t, f.worker.Process(t.Context(), stream, decided(t, "next", airtimeFlight, at.Add(time.Second), saying("next", "TEST123, hold short."))))
	assert.Equal(t, []string{"TEST123, hold short."}, f.spoken())
	reports := map[string]string{}
	for _, input := range told(t, f.streams, airtimeFlight) {
		reports[input.EventID] = input.Delivery.TransmissionID
	}
	assert.Equal(t, map[string]string{"taxi:undelivered": "taxi"}, reports, "its role reads one report, by its ID")
}

// A console that stops after settling a call and before publishing it leaves
// the next to publish what was settled, whatever has changed since: a call
// settled as said is said once, to everybody on the channel, and one settled as
// unsaid is reported and never said.
func TestTheNextConsolePublishesWhatWasSettled(t *testing.T) {
	const words = "TEST123, turn left heading one two zero."
	for name, tc := range map[string]struct {
		tuned, then contract.FrequencyHz
		said        []string
		unsaid      int
	}{
		"said, and the pilot has changed over": {airtimeChannel, 118_800_000, []string{words}, 0},
		"unsaid, and the pilot has come back":  {118_800_000, airtimeChannel, []string{}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			at := time.Now().UTC().Truncate(time.Millisecond)
			on := &aFrequency{records: []flight.Record{tunedIn(at, airtimeFlight, tc.tuned), tunedIn(at, "flight-b", airtimeChannel)}}
			var line *stopping
			f, _ := tapped(t, on, func(cfg *transmission.WorkerConfig) {
				line = &stopping{AirtimeStore: cfg.Arbiter.(*tappedLine).AirtimeStore, unpublished: true}
				cfg.Arbiter, cfg.Now = line, func() time.Time { return at }
			})
			vector := saying("vector", words)
			vector.Transmission.StaleAt = at.Add(5 * time.Second)
			stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
			require.ErrorIs(t, f.worker.Process(t.Context(), stream, decided(t, "vector", airtimeFlight, at, vector)), errDown)
			require.Empty(t, f.spoken())
			require.Empty(t, told(t, f.streams, airtimeFlight))

			line.unpublished = false
			on.records[0].ActiveFrequencyHz = tc.then
			at = at.Add(8 * time.Second)
			require.NoError(t, f.worker.Process(t.Context(), stream, decided(t, "next", "ai:nobody", at, saying("next", "next"))))
			assert.Equal(t, tc.said, f.spoken())
			assert.Len(t, heardBy(t, f.streams, "flight-b"), len(tc.said))
			assert.Equal(t, tc.said, f.aired())
			assert.Len(t, told(t, f.streams, airtimeFlight), tc.unsaid)
			_, waiting, err := f.airtime.Next(t.Context(), airtimeStation, "console-a")
			require.NoError(t, err)
			assert.False(t, waiting, "nothing is left in line")
		})
	}
}

// The record of what was said is written after the pilot is sent the words. One
// that could not be written is written on the next lap, and the pilot does not
// hear the words again for it.
func TestARecordThatCouldNotBeWrittenIsNotSaidAgain(t *testing.T) {
	f, streams := tapped(t, nil)
	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	streams.refused = transmission.AiredStream
	require.ErrorIs(t, f.worker.Process(t.Context(), stream,
		decided(t, "taxi", airtimeFlight, f.now, saying("taxi", "TEST123, taxi via Alpha."))), errDown)

	streams.refused = ""
	require.NoError(t, f.worker.Process(t.Context(), stream,
		decided(t, "next", airtimeFlight, f.now.Add(time.Second), saying("next", "TEST123, hold short."))))
	want := []string{"TEST123, taxi via Alpha.", "TEST123, hold short."}
	assert.Equal(t, want, f.spoken())
	assert.Equal(t, want, f.aired())
}

// overtaken is a frequency whose station another console takes while the worker
// is looking the aircraft up to send it something.
type overtaken struct {
	aFrequency
	take func()
}

func (o *overtaken) Get(ctx context.Context, id string) (flight.Record, bool, error) {
	o.take()
	return o.aFrequency.Get(ctx, id)
}

// A console that has lost the station on the way to saying something neither
// says it nor reports it: whoever has the station now does one or the other.
func TestAConsoleThatLostTheStationSettlesNothing(t *testing.T) {
	for name, channel := range map[string]contract.FrequencyHz{"to be said": airtimeChannel, "to be reported": 118_800_000} {
		t.Run(name, func(t *testing.T) {
			at := time.Now().UTC().Truncate(time.Millisecond)
			on := &overtaken{aFrequency: aFrequency{records: []flight.Record{tunedIn(at, airtimeFlight, channel)}}}
			f, _ := tapped(t, on)
			on.take = func() {
				require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-a"))
				held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
				require.NoError(t, err)
				require.True(t, held)
			}
			f.decide("taxi", contract.CategoryInstruction, "TEST123, taxi via Alpha.", at)
			assert.Empty(t, f.spoken())
			assert.Empty(t, told(t, f.streams, airtimeFlight))
			waiting, found, err := f.airtime.Next(t.Context(), airtimeStation, "console-b")
			require.NoError(t, err)
			require.True(t, found, "it is still in line")
			assert.Equal(t, "taxi", waiting.ID)
		})
	}
}
