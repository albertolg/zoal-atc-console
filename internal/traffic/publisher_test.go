package traffic_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// flights answers who asked for traffic.
type flights map[string]flight.Record

func (f flights) Get(_ context.Context, id string) (flight.Record, bool, error) {
	r, ok := f[id]
	return r, ok, nil
}

func streams(t *testing.T) *redisstore.Streams {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStreams(client)
}

func telemetry(t *testing.T, flightID string, at time.Time, lat, lon float64) event.Delivery {
	t.Helper()
	pitch := 3.0
	envelope, err := event.New("tel-"+flightID+at.Format(time.RFC3339Nano), event.TypePluginTelemetry, at,
		gateway.TelemetryReport{
			FlightID: flightID, ObservedAt: at,
			State: &wire.TelemetrySnapshot{LatitudeDeg: lat, LongitudeDeg: lon, AltitudeFtMSL: 374,
				OnGround: true, Callsign: flightID, ICAOType: "C172", PitchDeg: &pitch},
		})
	require.NoError(t, err)
	return event.Delivery{EntryID: "0-1", Event: envelope}
}

// readFrames is what the gateway would put on one flight's socket.
func readFrames(t *testing.T, s *redisstore.Streams, flightID string) []wire.Traffic {
	t.Helper()
	ctx := t.Context()
	stream := gateway.EgressStream(flightID)
	require.NoError(t, s.EnsureGroup(ctx, stream, "test"))
	deliveries, err := s.ReadNew(ctx, stream, "test", "test", 32, -1)
	require.NoError(t, err)
	var frames []wire.Traffic
	for _, d := range deliveries {
		var egress gateway.Egress
		require.NoError(t, json.Unmarshal(d.Event.Payload, &egress))
		var frame wire.Traffic
		require.NoError(t, json.Unmarshal(egress.Frame, &frame))
		if frame.Type == wire.TypeTraffic {
			frames = append(frames, frame)
		}
	}
	return frames
}

func targetsByID(frames []wire.Traffic) map[string]wire.TrafficAircraft {
	out := map[string]wire.TrafficAircraft{}
	for _, f := range frames {
		for _, t := range f.Targets {
			out[t.ID] = t
		}
	}
	return out
}

// An AI aircraft as its fleet writes it: under its simulated flight ID, at a
// sample time ahead of the clock.
func aiAhead(id string, at time.Time, lat, lon float64) traffic.Participant {
	return traffic.Participant{FlightID: id, Callsign: "JZA450", ICAOType: "CRJ9", ModeS: 0xC18001,
		ObservedAt: at.Add(2 * time.Second), State: traffic.State{LatDeg: lat, LonDeg: lon, AltFtMSL: 3000}}
}

// relay is one console's publisher over its own store, with a clock the test
// moves.
type relay struct {
	t         *testing.T
	streams   *redisstore.Streams
	store     *traffic.MemoryStore
	publisher *traffic.Publisher
	now       time.Time
}

// newRelay is a relay for the flights in who. cfg holds what the test adds;
// the consumer and the clock are the relay's.
func newRelay(t *testing.T, who flights, cfg traffic.PublisherConfig) *relay {
	t.Helper()
	r := &relay{t: t, streams: streams(t), now: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	cfg.Consumer, cfg.Now = "test", func() time.Time { return r.now }
	if cfg.PictureFor == 0 { // the clock stands still between a test's reports
		cfg.PictureFor = -1
	}
	r.store = traffic.NewMemoryStore(cfg.Now)
	publisher, err := traffic.NewPublisher(r.store, traffic.NewMemoryLedger(), who, r.streams, cfg, nil)
	require.NoError(t, err)
	r.publisher = publisher
	return r
}

// newRelayToBravo is a relay in which alpha and bravo both draw traffic, and
// bravo has reported and read what that brought, so the next frame there is
// alpha's.
func newRelayToBravo(t *testing.T) *relay {
	t.Helper()
	who := flights{
		"alpha": {Capabilities: []string{wire.CapabilityTraffic}},
		"bravo": {Capabilities: []string{wire.CapabilityTraffic}},
	}
	r := newRelay(t, who, traffic.PublisherConfig{})
	r.reports("bravo", 45.321, -75.669)
	r.frames("bravo")
	return r
}

// reports is a flight's telemetry reaching the publisher now.
func (r *relay) reports(flightID string, lat, lon float64) {
	r.t.Helper()
	require.NoError(r.t, r.publisher.Process(r.t.Context(), []event.Delivery{telemetry(r.t, flightID, r.now, lat, lon)}))
}

// frames is what has reached one flight's socket since it was last read.
func (r *relay) frames(flightID string) []wire.Traffic {
	r.t.Helper()
	return readFrames(r.t, r.streams, flightID)
}

// A real pilot's report is relayed at once to every pilot near them who
// draws traffic, drawn 1.5 s late; never to themselves, never to a client
// that did not ask, never past 30 NM. AI aircraft come in the frame each pilot
// is sent on their own report, drawn at the present from a sample ahead of
// the clock, and an AI aircraft's own telemetry is not drawn at all.
func TestPilotsAreRelayedAsTheyReportAndAIAircraftAhead(t *testing.T) {
	ctx := t.Context()
	who := flights{
		"alpha": {Capabilities: []string{wire.CapabilityTraffic}},
		"bravo": {Capabilities: []string{wire.CapabilityTraffic}},
		"far":   {Capabilities: []string{wire.CapabilityTraffic}},
		"plain": {},
	}
	r := newRelay(t, who, traffic.PublisherConfig{})

	_, err := r.store.PutParticipant(ctx, aiAhead("ai:tt:1:1", r.now, 45.33, -75.66))
	require.NoError(t, err)
	r.reports("ai:tt:1:1", 45.33, -75.66)
	r.reports("far", 46.5, -75.67)
	r.reports("plain", 45.320, -75.668)
	r.reports("bravo", 45.321, -75.669)
	r.frames("bravo")
	r.frames("far")
	r.reports("alpha", 45.322, -75.670)

	alpha := targetsByID(r.frames("alpha"))
	require.Contains(t, alpha, "ai:tt:1:1")
	ai := alpha["ai:tt:1:1"]
	assert.Equal(t, wire.TrafficKindAI, ai.Kind)
	assert.Equal(t, int64(0), ai.RenderDelayMs)
	assert.Equal(t, r.now.Add(2*time.Second).UnixMilli(), ai.TMs, "the sample ahead of the clock")
	assert.Equal(t, "JZA", ai.Airline)
	assert.NotContains(t, alpha, "participant:ai:tt:1:1", "an AI aircraft's telemetry was drawn")
	assert.Contains(t, alpha, "participant:bravo")
	assert.Contains(t, alpha, "participant:plain", "a pilot without traffic is still drawn")
	assert.NotContains(t, alpha, "participant:alpha")
	assert.NotContains(t, alpha, "participant:far", "past 30 NM")
	assert.Equal(t, traffic.ParticipantRenderDelay.Milliseconds(), alpha["participant:bravo"].RenderDelayMs)

	// alpha's report went out to bravo at once, as a frame of one.
	bravo := r.frames("bravo")
	require.Len(t, bravo, 1)
	require.Len(t, bravo[0].Targets, 1)
	assert.Equal(t, "participant:alpha", bravo[0].Targets[0].ID)
	assert.Empty(t, r.frames("far"), "relayed past 30 NM")
	assert.Empty(t, r.frames("plain"), "sent to a client that did not ask")

	// Within the interval alpha gets no AI frame, and bravo no second relay
	// of alpha: at most one each RelayInterval.
	r.reports("alpha", 45.322, -75.670)
	assert.Empty(t, r.frames("alpha"))
	assert.Empty(t, r.frames("bravo"), "relayed twice inside the relay interval")
	r.now = r.now.Add(time.Second)
	r.reports("alpha", 45.322, -75.670)
	assert.Len(t, r.frames("bravo"), 1, "relayed again after the interval")
	again := r.frames("alpha")
	require.Len(t, again, 1)
	ids := targetsByID(again)
	assert.NotContains(t, ids, "ai:tt:1:1", "an AI sample already sent is sent again")
	assert.NotContains(t, ids, "participant:bravo", "a pilot already relayed is not repeated")
	assert.Empty(t, again[0].Removed, "a target not resent is not removed")

	// A new sample of the AI aircraft is sent.
	_, err = r.store.PutParticipant(ctx, aiAhead("ai:tt:1:1", r.now, 45.331, -75.661))
	require.NoError(t, err)
	r.now = r.now.Add(time.Second)
	r.reports("alpha", 45.322, -75.670)
	ids = targetsByID(r.frames("alpha"))
	assert.Contains(t, ids, "ai:tt:1:1", "a new AI sample")
}

// A pilot reporting five times a second on the ground is relayed about
// twice a second (docs/architecture/traffic.md, "How often: measured"); one
// reporting twice a second, every time.
// A cockpit that draws only the aircraft near it (traffic_far_v1) is sent the
// ones it hears as well, out to 85 NM, for its TCAS; one that draws whatever
// it is sent still gets 30 NM. Both kinds of target, and nothing past 85.
func TestACockpitThatDrawsOnlyTheNearOnesIsSentTheOnesItHears(t *testing.T) {
	ctx := t.Context()
	who := flights{
		"culls": {Capabilities: []string{wire.CapabilityTraffic, wire.CapabilityTrafficFar}},
		"draws": {Capabilities: []string{wire.CapabilityTraffic}},
		"heard": {},
	}
	r := newRelay(t, who, traffic.PublisherConfig{})

	// 65 NM north of the two cockpits, and 100 NM.
	_, err := r.store.PutParticipant(ctx, aiAhead("ai:tt:1:1", r.now, 46.4, -75.67))
	require.NoError(t, err)
	_, err = r.store.PutParticipant(ctx, aiAhead("ai:tt:1:2", r.now, 47.0, -75.67))
	require.NoError(t, err)
	r.reports("draws", 45.321, -75.669)
	r.reports("culls", 45.322, -75.670)
	r.reports("heard", 46.4, -75.66)

	culls := targetsByID(r.frames("culls"))
	assert.Contains(t, culls, "ai:tt:1:1", "an AI aircraft in hearing range")
	assert.Contains(t, culls, "participant:heard", "a pilot in hearing range")
	assert.NotContains(t, culls, "ai:tt:1:2", "past 85 NM")

	draws := targetsByID(r.frames("draws"))
	assert.NotContains(t, draws, "ai:tt:1:1", "past 30 NM, to a cockpit that would draw it")
	assert.NotContains(t, draws, "participant:heard", "past 30 NM, to a cockpit that would draw it")
	assert.Contains(t, draws, "participant:culls")
}

func TestARelayIsCappedAtTheRelayInterval(t *testing.T) {
	r := newRelayToBravo(t)

	relayed := func(every time.Duration, reports int) int {
		for range reports {
			r.now = r.now.Add(every)
			r.reports("alpha", 45.322, -75.670)
		}
		return len(r.frames("bravo"))
	}
	assert.Equal(t, 4, relayed(200*time.Millisecond, 10), "5 Hz for two seconds")
	assert.Equal(t, 4, relayed(500*time.Millisecond, 4), "2 Hz passes untouched")
}

// A pilot who goes quiet is removed from the others' frames by name.
func TestAPilotWhoGoesQuietIsRemoved(t *testing.T) {
	who := flights{"alpha": {Capabilities: []string{wire.CapabilityTraffic}}, "bravo": {}}
	r := newRelay(t, who, traffic.PublisherConfig{})

	r.reports("bravo", 45.321, -75.669)
	r.reports("alpha", 45.322, -75.670)
	require.Len(t, r.frames("alpha")[0].Targets, 1)

	r.now = r.now.Add(30 * time.Second)
	r.reports("alpha", 45.322, -75.670)
	frames := r.frames("alpha")
	require.Len(t, frames, 1)
	assert.Empty(t, frames[0].Targets)
	assert.Equal(t, []string{"participant:bravo"}, frames[0].Removed)
}

func TestAirlineIsTheDesignatorACallsignStartsWith(t *testing.T) {
	assert.Equal(t, "JZA", traffic.Airline("JZA450"))
	assert.Equal(t, "", traffic.Airline("CGABC"))
	assert.Equal(t, "", traffic.Airline("N123"))
}

// Each target carries the field it filed to, for its tag: an AI aircraft
// its timetable's, a real pilot theirs, and one who filed nothing none.
func TestTargetsCarryWhereTheyFiledTo(t *testing.T) {
	ctx := t.Context()
	who := flights{
		"alpha": {Capabilities: []string{wire.CapabilityTraffic}},
		"bravo": {Capabilities: []string{wire.CapabilityTraffic}},
		"plain": {},
	}
	filed := map[string]string{"bravo": "KSFO"}
	r := newRelay(t, who, traffic.PublisherConfig{
		Destination: func(_ context.Context, flightID string) string { return filed[flightID] }})

	ai := aiAhead("ai:tt:1:1", r.now, 45.33, -75.66)
	ai.Destination = "CYYZ"
	_, err := r.store.PutParticipant(ctx, ai)
	require.NoError(t, err)
	r.reports("bravo", 45.321, -75.669)
	r.reports("plain", 45.320, -75.668)
	r.reports("alpha", 45.322, -75.670)

	alpha := targetsByID(r.frames("alpha"))
	assert.Equal(t, "CYYZ", alpha["ai:tt:1:1"].Destination)
	assert.Equal(t, "KSFO", alpha["participant:bravo"].Destination)
	assert.Empty(t, alpha["participant:plain"].Destination)
}

// A pilot is drawn at when their report was true: the simulator's clock as the
// gateway mapped it, not the moment the gateway read the frame. Freshness is
// still the read: a report sampled long ago but read now is current.
func TestAPilotIsDrawnAtWhenTheReportWasTrue(t *testing.T) {
	ctx := t.Context()
	r := newRelayToBravo(t)

	sampled := r.now.Add(-140 * time.Millisecond)
	delivery := telemetry(t, "alpha", r.now, 45.322, -75.670)
	var report gateway.TelemetryReport
	require.NoError(t, json.Unmarshal(delivery.Event.Payload, &report))
	report.SampledAt = sampled
	envelope, err := event.New("tel-alpha-sampled", event.TypePluginTelemetry, r.now, report)
	require.NoError(t, err)
	require.NoError(t, r.publisher.Process(ctx, []event.Delivery{{EntryID: "0-2", Event: envelope}}))

	relayed := targetsByID(r.frames("bravo"))
	require.Contains(t, relayed, "participant:alpha")
	assert.Equal(t, sampled.UnixMilli(), relayed["participant:alpha"].TMs, "drawn at the simulator's time")

	pilots, err := r.store.Participants(ctx, r.now, time.Second)
	require.NoError(t, err)
	assert.Len(t, pilots, 2, "fresh by when it was read")
}

// Two consoles read one telemetry stream, so a pilot's reports land on each in
// turn. Sharing one ledger, together they send what one console would: each AI
// sample once, and a frame at most once each interval.
func TestConsolesSharingALedgerSendEachSampleOnce(t *testing.T) {
	ctx := t.Context()
	s := streams(t)
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := traffic.NewMemoryStore(clock)
	who := flights{"alpha": {Capabilities: []string{wire.CapabilityTraffic}}}
	consoles := make([]*traffic.Publisher, 2)
	for i := range consoles {
		consoles[i], err = traffic.NewPublisher(store, redisstore.NewTrafficLedgerStore(client), who, s,
			traffic.PublisherConfig{Consumer: "test", Now: clock}, nil)
		require.NoError(t, err)
	}

	sent := map[int64]int{}
	frames := 0
	for tick := range 50 { // ten seconds of 5 Hz reports
		if tick%5 == 0 { // a new sample each second
			_, err := store.PutParticipant(ctx, aiAhead("ai:tt:1:1", now, 45.33+float64(tick)*1e-4, -75.66))
			require.NoError(t, err)
		}
		require.NoError(t, consoles[tick%2].Process(ctx, []event.Delivery{telemetry(t, "alpha", now, 45.322, -75.670)}))
		for _, f := range readFrames(t, s, "alpha") {
			frames++
			for _, target := range f.Targets {
				sent[target.TMs]++
			}
		}
		now = now.Add(200 * time.Millisecond)
	}
	require.Len(t, sent, 10, "every sample reached the cockpit")
	for at, n := range sent {
		assert.Equal(t, 1, n, "the sample for %d was sent %d times", at, n)
	}
	assert.LessOrEqual(t, frames, 20, "a frame each half second, not one per console")
}

// A pilot whose reports have waited is carried once, where they are now: the
// places they have left are relayed to nobody, and every report is done with.
func TestOnlyTheNewestOfAPilotsWaitingReportsIsRelayed(t *testing.T) {
	r := newRelayToBravo(t)
	var waiting []event.Delivery
	for i := range 4 {
		waiting = append(waiting, telemetry(t, "alpha", r.now.Add(time.Duration(i)*time.Second), 45.322+float64(i)*1e-3, -75.670))
	}
	waiting[2], waiting[3] = waiting[3], waiting[2] // one console's claim of another's entry comes late
	require.NoError(t, r.publisher.Process(t.Context(), waiting))

	bravo := r.frames("bravo")
	require.Len(t, bravo, 1)
	require.Len(t, bravo[0].Targets, 1)
	assert.InDelta(t, 45.325, bravo[0].Targets[0].LatDeg, 1e-9)
}

// counted is a store that counts how often the whole picture is read.
type counted struct {
	*traffic.MemoryStore
	reads int
}

func (c *counted) Participants(ctx context.Context, now time.Time, maxAge time.Duration) ([]traffic.Participant, error) {
	c.reads++
	return c.MemoryStore.Participants(ctx, now, maxAge)
}

// The picture is every aircraft there is, so one read of it serves the reports
// that arrive within a quarter of a second, and no longer.
func TestReportsArrivingTogetherShareOneReadOfThePicture(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := &counted{MemoryStore: traffic.NewMemoryStore(clock)}
	publisher, err := traffic.NewPublisher(store, traffic.NewMemoryLedger(), flights{}, streams(t),
		traffic.PublisherConfig{Consumer: "test", Now: clock}, nil)
	require.NoError(t, err)
	report := func(flightID string) {
		require.NoError(t, publisher.Process(t.Context(), []event.Delivery{telemetry(t, flightID, now, 45.32, -75.67)}))
	}
	report("alpha")
	report("bravo")
	now = now.Add(200 * time.Millisecond)
	report("alpha")
	assert.Equal(t, 1, store.reads)
	now = now.Add(50 * time.Millisecond)
	report("alpha")
	assert.Equal(t, 2, store.reads)
}

// What a client asked for is remembered for a few seconds and then read again,
// and one that has not asked yet is asked about every time, so a cockpit that
// has just connected waits for nothing.
func TestAClientThatStartsOrStopsDrawingTrafficIsNoticed(t *testing.T) {
	who := flights{"alpha": {Capabilities: []string{wire.CapabilityTraffic}}, "bravo": {}}
	r := newRelay(t, who, traffic.PublisherConfig{})
	r.reports("bravo", 45.321, -75.669)
	r.reports("alpha", 45.322, -75.670)
	assert.Empty(t, r.frames("bravo"), "bravo has not asked")

	who["bravo"] = flight.Record{Capabilities: []string{wire.CapabilityTraffic}}
	r.now = r.now.Add(time.Second)
	r.reports("alpha", 45.322, -75.670)
	assert.Len(t, r.frames("bravo"), 1, "bravo asked")

	who["bravo"] = flight.Record{}
	r.now = r.now.Add(6 * time.Second)
	r.reports("alpha", 45.322, -75.670)
	assert.Empty(t, r.frames("bravo"), "bravo's client no longer draws it")
}

// The publisher takes what is waiting on the stream and leaves none of it
// behind, the aircraft the console flies included.
func TestThePublisherWorksThroughWhatIsWaiting(t *testing.T) {
	r := newRelay(t, flights{}, traffic.PublisherConfig{Pace: event.Pace{ReadBlock: 10 * time.Millisecond}})
	for i := range 300 {
		id := []string{"alpha", "bravo", "ai:tt:1:1"}[i%3]
		_, err := r.streams.Publish(t.Context(), gateway.TelemetryStream,
			telemetry(t, id, r.now.Add(time.Duration(i)*time.Millisecond), 45.32, -75.67).Event)
		require.NoError(t, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.publisher.Run(ctx) }()
	assert.Eventually(t, func() bool {
		stats, err := r.streams.Stats(t.Context(), gateway.TelemetryStream)
		if err != nil || len(stats) != 1 || len(stats[0].Groups) != 1 {
			return false
		}
		return stats[0].Groups[0].Lag == 0 && stats[0].Groups[0].Pending == 0
	}, 10*time.Second, 20*time.Millisecond)
	stop()
	require.NoError(t, <-done)
	drawn, err := r.store.Participants(t.Context(), r.now, time.Minute)
	require.NoError(t, err)
	assert.Len(t, drawn, 2, "the pilots, and not the aircraft the console flies")
}
