package model

import (
	"context"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/weather"
)

// What an operator needs to know about a console is not how many things it has
// ever done. It is whether work is piling up somewhere, and whether anything
// has been refused outright.
//
// Both of those are already written down. Every hop in this system is a Redis
// stream with a consumer group on it, so the queue depth, the unacknowledged
// work and the distance a reader has fallen behind are facts Redis already
// holds — no counter has to be threaded through a worker to find them out, and
// none can drift from what actually happened. A console reports the streams it
// knows about, not the ones it happens to host: a stream nobody on this
// instance reads is exactly where a fleet's work goes missing.

// Metrics is every metric family, in the order it is written.
type Metrics struct {
	Families []Family
}

// Family is one metric: its name, kind and help, and a sample per label set.
type Family struct {
	Name    string
	Kind    string
	Help    string
	Samples []Sample
}

// Sample is one value of a family.
type Sample struct {
	Labels []Label
	Value  float64
}

// Label is one label of a sample.
type Label struct {
	Name, Value string
}

func gauge(name, help string, samples ...Sample) Family {
	return Family{Name: name, Kind: "gauge", Help: help, Samples: samples}
}

func sample(value float64, labels ...string) Sample {
	out := Sample{Value: value}
	for i := 0; i+1 < len(labels); i += 2 {
		out.Labels = append(out.Labels, Label{Name: labels[i], Value: labels[i+1]})
	}
	return out
}

// Metrics reads every number when it is asked for. Nothing here is registered
// at startup or incremented anywhere: it is read from the system rather than
// from a tally this console keeps about itself.
func (o *Operator) Metrics(ctx context.Context) Metrics {
	var out Metrics
	add := func(family Family) { out.Families = append(out.Families, family) }

	add(gauge("atc_console_up",
		"Whether this console process is serving. Always 1: an instance that is not does not answer.",
		sample(1)))
	add(gauge("atc_console_uptime_seconds", "How long this console has been running.",
		sample(math.Round(time.Since(o.Started).Seconds()))))

	failing := gauge("atc_component_failing",
		"Consecutive failures of a hosted component that is currently restarting.")
	byName := o.failing()
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		failing.Samples = append(failing.Samples, sample(float64(byName[name].Runs), "component", name))
	}
	add(failing)

	hosted := gauge("atc_component_hosted", "Components this instance hosts.")
	for _, component := range o.Components {
		hosted.Samples = append(hosted.Samples, sample(1, "component", component))
	}
	for _, role := range o.roles() {
		hosted.Samples = append(hosted.Samples, sample(1, "component", "controller-"+string(role)))
	}
	add(hosted)

	const readableHelp = "Whether shared state answered when these numbers were read."
	stats, err := o.Streams.Stats(ctx, KnownStreams()...)
	if err != nil {
		// Shared state is the thing being measured, so failing to reach it is
		// an answer rather than an error page: what the console could say
		// about itself is already written above.
		add(gauge("atc_stream_readable", readableHelp, sample(0)))
		return out
	}
	add(gauge("atc_stream_readable", readableHelp, sample(1)))

	sort.Slice(stats, func(i, j int) bool { return stats[i].Stream < stats[j].Stream })
	entries := gauge("atc_stream_entries", "Entries currently held in a durable stream.")
	pending := gauge("atc_stream_pending",
		"Work a consumer group has claimed and not acknowledged. A few is a console mid-turn; a growing number is work nobody is finishing.")
	lag := gauge("atc_stream_lag", "Entries a consumer group has never read.")
	consumers := gauge("atc_stream_consumers", "Consumers registered in a group across the fleet.")
	held := map[string]int64{}
	for _, stat := range stats {
		held[stat.Stream] = stat.Entries
		entries.Samples = append(entries.Samples, sample(float64(stat.Entries), "stream", stat.Stream))
		for _, group := range stat.Groups {
			pending.Samples = append(pending.Samples,
				sample(float64(group.Pending), "stream", stat.Stream, "group", group.Group))
			lag.Samples = append(lag.Samples,
				sample(float64(group.Lag), "stream", stat.Stream, "group", group.Group))
			consumers.Samples = append(consumers.Samples,
				sample(float64(group.Consumers), "stream", stat.Stream, "group", group.Group))
		}
	}
	add(entries)
	add(pending)
	add(lag)
	add(consumers)

	// Dead letters are reported even when there are none, unlike the queues
	// above. A stream that is empty because the console is keeping up and a
	// stream that is empty because nothing is watching it look identical
	// from a missing metric, and this is the one an operator alerts on.
	dead := gauge("atc_dead_letter_entries", "Messages the console refused outright. No retry will move these.")
	for _, stream := range DeadLetterStreams() {
		dead.Samples = append(dead.Samples, sample(float64(held[stream]), "stream", stream))
	}
	add(dead)
	return out
}

// KnownStreams is every durable stream this system publishes to, with the
// per-role ones expanded. Per-flight egress queues are deliberately absent:
// there is one per connected aircraft, they are the gateway's own plumbing,
// and a metric per pilot is a cardinality problem rather than an answer.
func KnownStreams() []string {
	streams := []string{
		gateway.PresenceStream, gateway.TelemetryStream, gateway.DeliveryStream,
		gateway.WeatherStream, turn.CompletedStream,
		turn.DeadLetterStream, routing.DeadLetterStream, weather.DeadLetterStream,
		surveillance.ChangedStream, transmission.DeadLetterStream,
	}
	for _, role := range contract.Roles {
		streams = append(streams,
			atcruntime.ControllerInputStream(role),
			atcruntime.ControllerPilotStream(role),
			atcruntime.ControllerOutcomeStream(role),
			atcruntime.ControllerDeadLetterStream(role))
	}
	return streams
}

// DeadLetterStreams are the streams that only ever hold work the console
// refused. Anything in one of them is a message no retry will fix, which is
// why they are worth naming separately from the queues that are supposed to
// have things in them.
func DeadLetterStreams() []string {
	streams := []string{
		turn.DeadLetterStream, routing.DeadLetterStream,
		weather.DeadLetterStream, transmission.DeadLetterStream,
	}
	for _, role := range contract.Roles {
		streams = append(streams, atcruntime.ControllerDeadLetterStream(role))
	}
	return streams
}
