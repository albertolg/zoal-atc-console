package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

const (
	// aiEgressPrefix begins the egress stream of a flight the console flies:
	// gateway.EgressStream of a flight.SimulatedPrefix flight ID, written out
	// because this package imports neither.
	aiEgressPrefix = "plugin-egress-ai:"

	flowMaxLength int64 = 20_000
	flowStream          = "event-flow"
	// flowBodyLimit is the largest envelope the journal copies whole. A larger
	// one, such as the simulator's weather file, is journalled by its identity
	// and size: the journal is a diagnostic and not worth the memory of a
	// second copy.
	flowBodyLimit = 64 << 10
)

// StreamCap is how many entries a stream keeps.
//
// Entry sizes differ by orders of magnitude, so each stream's cap is set by
// what one of its entries weighs; a single cap for all would bound the count
// but not the memory. A weather file is about 480 KB. A controller input is 12
// to 17 KB at a busy field, because a world change carries the traffic picture
// around the aircraft.
//
// Each cap still keeps far more than any consumer lags by: eight hours of
// weather at one file every ten minutes, and enough minutes of controller
// inputs for /v1/trace and replay. TestStreamCapsFitTheMemoryBudget checks the
// total.
func StreamCap(stream string) int64 {
	switch {
	case stream == "plugin-weather":
		return 50
	case strings.HasPrefix(stream, "controller-input-"):
		if strings.HasSuffix(stream, "-pilot") {
			// Inputs for real pilots only: a few flights rather than a fleet.
			return 2_000
		}
		return 3_000
	case strings.HasPrefix(stream, aiEgressPrefix):
		// An aircraft the console flies reads its egress through the gateway's
		// group and acknowledges each frame at once, and nothing reads it
		// again. A real pilot's egress keeps the default, because it has to
		// outlast a dropped socket.
		return 500
	case stream == "controller-menu" || stream == "menu-requested":
		// A menu is replaced by the next turn's, so this holds every flight's
		// last several.
		return 2_000
	case stream == "controller-guidance":
		// Guidance is also replaced by the next turn's, and only Ground
		// publishes it.
		return 2_000
	case stream == flowStream:
		return flowMaxLength
	default:
		return 20_000
	}
}

// Streams is the Redis Streams adapter for versioned internal events. Logical
// stream names are namespaced by Client and never escape infrastructure code.
type Streams struct {
	redis *Client
	// flights is which flight each pending controller input is about, for
	// PendingBefore.
	flights entryFlights
}

func NewStreams(client *Client) *Streams { return &Streams{redis: client} }

func (s *Streams) key(name string) string { return s.redis.Key("stream", name) }

// EnsureGroup creates a durable consumer group that starts at the beginning of
// an existing stream. Controller work must not skip inputs produced while no
// console instance was running.
func (s *Streams) EnsureGroup(ctx context.Context, stream, group string) error {
	err := s.redis.Raw().XGroupCreateMkStream(ctx, s.key(stream), group, "0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return fmt.Errorf("redis streams: create group %s on %s: %w", group, stream, err)
	}
	// Lift any expiry left by ExpireStream, since XADD does not clear a TTL. A
	// per-flight queue that expired under a live consumer group would take the
	// group and its pending entries with it.
	if err := s.redis.Raw().Persist(ctx, s.key(stream)).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis streams: persist %s: %w", stream, err)
	}
	return nil
}

func (s *Streams) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	body, journalled, err := streamBodies(envelope)
	if err != nil {
		return "", err
	}
	id, err := s.redis.Raw().XAdd(ctx, &redisgo.XAddArgs{
		Stream: s.key(stream), MaxLen: StreamCap(stream), Approx: true,
		Values: map[string]any{"envelope": string(body)},
	}).Result()
	if err != nil {
		return "", fmt.Errorf("redis streams: publish %s to %s: %w", envelope.ID, stream, err)
	}
	// The diagnostic journal is best-effort. Failing here would make the caller
	// retry an authority event that has already been published, duplicating the
	// work.
	s.journal(ctx, stream, journalled)
	return id, nil
}

// PublishEach is Publish for several envelopes that go out together, in one trip
// to Redis. One that failed does not stop the others, and the first failure is
// the error.
func (s *Streams) PublishEach(ctx context.Context, outgoing []event.Addressed) error {
	var first error
	failed := func(out event.Addressed, err error) {
		if first == nil {
			first = fmt.Errorf("redis streams: publish %s to %s: %w", out.Event.ID, out.Stream, err)
		}
	}
	added := make(map[int]*redisgo.StringCmd, len(outgoing))
	pipe := s.redis.Raw().Pipeline()
	for i, out := range outgoing {
		body, journalled, err := streamBodies(out.Event)
		if err != nil {
			failed(out, err)
			continue
		}
		added[i] = pipe.XAdd(ctx, &redisgo.XAddArgs{
			Stream: s.key(out.Stream), MaxLen: StreamCap(out.Stream), Approx: true,
			Values: map[string]any{"envelope": string(body)},
		})
		// Best-effort, as in Publish.
		pipe.XAdd(ctx, s.journalEntry(out.Stream, journalled))
	}
	if len(added) == 0 {
		return first
	}
	_, _ = pipe.Exec(ctx)
	for i, out := range outgoing {
		if result, sent := added[i]; sent && result.Err() != nil {
			failed(out, result.Err())
		}
	}
	return first
}

func (s *Streams) journal(ctx context.Context, stream string, body []byte) {
	_, _ = s.redis.Raw().XAdd(ctx, s.journalEntry(stream, body)).Result()
}

func (s *Streams) journalEntry(stream string, body []byte) *redisgo.XAddArgs {
	return &redisgo.XAddArgs{
		Stream: s.key(flowStream), MaxLen: flowMaxLength, Approx: true,
		Values: map[string]any{"stream": stream, "envelope": string(body)},
	}
}

// publishOnce puts an envelope on its stream unless one of the same ID was put
// there since a moment, and reports whether it did. An envelope begins with its
// ID.
var publishOnce = redisgo.NewScript(`
for _, entry in ipairs(redis.call('XREVRANGE', KEYS[1], '+', ARGV[1])) do
  if string.sub(entry[2][2], 1, #ARGV[2]) == ARGV[2] then
    return 0
  end
end
redis.call('XADD', KEYS[1], 'MAXLEN', '~', ARGV[3], '*', 'envelope', ARGV[4])
return 1
`)

// clocksApart is how far apart the clocks of two Redis nodes are taken to be.
const clocksApart = 5 * time.Second

// publishOnce is Publish for a stream whose reader would act on a repeat. It
// reads every entry since that moment, so it is for a quiet stream, such as one
// flight's egress, and a recent moment.
func (s *Streams) publishOnce(ctx context.Context, stream string, envelope event.Envelope, since time.Time) (bool, error) {
	body, journalled, err := streamBodies(envelope)
	if err != nil {
		return false, err
	}
	id, err := json.Marshal(envelope.ID)
	if err != nil {
		return false, fmt.Errorf("redis streams: encode the id of %s: %w", envelope.ID, err)
	}
	published, err := publishOnce.Run(ctx, s.redis.Raw(), []string{s.key(stream)},
		since.Add(-clocksApart).UnixMilli(), `{"id":`+string(id)+`,`, StreamCap(stream), string(body)).Int64()
	if err != nil {
		return false, fmt.Errorf("redis streams: publish %s to %s once: %w", envelope.ID, stream, err)
	}
	if published == 1 {
		s.journal(ctx, stream, journalled)
	}
	return published == 1, nil
}

// streamBodies is an envelope as its stream carries it, and as the journal does.
func streamBodies(envelope event.Envelope) (body, journalled []byte, err error) {
	if err := envelope.Validate(); err != nil {
		return nil, nil, err
	}
	body, err = json.Marshal(envelope)
	if err != nil {
		return nil, nil, fmt.Errorf("redis streams: encode %s: %w", envelope.ID, err)
	}
	if len(body) > flowBodyLimit {
		return body, journalStub(envelope, len(body)), nil
	}
	return body, body, nil
}

func (s *Streams) RecentFlow(ctx context.Context, count int64) ([]event.FlowRecord, error) {
	if count <= 0 {
		count = 100
	}
	messages, err := s.redis.Raw().XRevRangeN(ctx, s.key(flowStream), "+", "-", count).Result()
	if errors.Is(err, redisgo.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis streams: recent event flow: %w", err)
	}
	records, err := decodeFlow(messages)
	if err != nil {
		return nil, err
	}
	for left, right := 0, len(records)-1; left < right; left, right = left+1, right-1 {
		records[left], records[right] = records[right], records[left]
	}
	return records, nil
}

// TraceFlow returns every journalled envelope carrying one correlation ID,
// oldest first.
//
// The journal has no index, so it scans backwards from the newest entry, over
// at most scan entries. A turn's hops are close together, and the bound keeps a
// query for a turn that has aged out from walking the whole journal.
func (s *Streams) TraceFlow(ctx context.Context, correlation string, scan int64) ([]event.FlowRecord, error) {
	correlation = strings.TrimSpace(correlation)
	if correlation == "" {
		return nil, fmt.Errorf("redis streams: trace needs a correlation id")
	}
	if scan <= 0 || scan > flowMaxLength {
		scan = flowMaxLength
	}
	records, err := s.RecentFlow(ctx, scan)
	if err != nil {
		return nil, err
	}
	var matched []event.FlowRecord
	for _, record := range records {
		// The turn's first event carries the correlation as its own ID, so both
		// are matched.
		if record.Event.CorrelationID == correlation || record.Event.ID == correlation {
			matched = append(matched, record)
		}
	}
	return matched, nil
}

func (s *Streams) ReadFlow(ctx context.Context, after string, count int64, block time.Duration) ([]event.FlowRecord, error) {
	if strings.TrimSpace(after) == "" {
		after = "$"
	}
	if count <= 0 {
		count = 100
	}
	streams, err := s.redis.blockingReads().XRead(ctx, &redisgo.XReadArgs{
		Streams: []string{s.key(flowStream), after}, Count: count, Block: block,
	}).Result()
	if errors.Is(err, redisgo.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis streams: follow event flow: %w", err)
	}
	var records []event.FlowRecord
	for _, stream := range streams {
		decoded, err := decodeFlow(stream.Messages)
		if err != nil {
			return nil, err
		}
		records = append(records, decoded...)
	}
	return records, nil
}

func (s *Streams) ReadNew(ctx context.Context, stream, group, consumer string, count int64, block time.Duration) ([]event.Delivery, error) {
	streams, err := s.redis.blockingReads().XReadGroup(ctx, &redisgo.XReadGroupArgs{
		Group: group, Consumer: consumer, Streams: []string{s.key(stream), ">"},
		Count: count, Block: block,
	}).Result()
	if errors.Is(err, redisgo.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis streams: read %s/%s: %w", stream, group, err)
	}
	return decodeStreams(streams), nil
}

func (s *Streams) ClaimStale(ctx context.Context, stream, group, consumer string, minIdle time.Duration, count int64) ([]event.Delivery, error) {
	if count <= 0 {
		count = 32
	}
	start := "0-0"
	var claimed []redisgo.XMessage
	for int64(len(claimed)) < count {
		messages, next, err := s.redis.Raw().XAutoClaim(ctx, &redisgo.XAutoClaimArgs{
			Stream: s.key(stream), Group: group, Consumer: consumer,
			MinIdle: minIdle, Start: start, Count: count - int64(len(claimed)),
		}).Result()
		if errors.Is(err, redisgo.Nil) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("redis streams: claim %s/%s: %w", stream, group, err)
		}
		claimed = append(claimed, messages...)
		if next == "0-0" || next == start {
			break
		}
		start = next
	}
	return decodeMessages(claimed), nil
}

// Hold renews this consumer's claim on entries it is still working on, so
// stale reclaim does not hand them to another consumer. XCLAIM to the same
// consumer with no minimum idle resets their idle time; JUSTID keeps it from
// counting as a redelivery.
func (s *Streams) Hold(ctx context.Context, stream, group, consumer string, entryIDs ...string) error {
	if len(entryIDs) == 0 {
		return nil
	}
	err := s.redis.Raw().XClaimJustID(ctx, &redisgo.XClaimArgs{
		Stream: s.key(stream), Group: group, Consumer: consumer,
		MinIdle: 0, Messages: entryIDs,
	}).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis streams: hold %s/%s: %w", stream, group, err)
	}
	return nil
}

// Take claims the entries named for consumer, each only if it has been idle
// for at least minIdle, and returns those it got. XCLAIM checks the idle time
// and moves the entry in one step, so of two consumers taking one entry the
// second finds it no longer idle and gets nothing. An entry trimmed from the
// stream is dropped from the pending list and not returned.
func (s *Streams) Take(ctx context.Context, stream, group, consumer string, minIdle time.Duration, entryIDs ...string) ([]event.Delivery, error) {
	if len(entryIDs) == 0 {
		return nil, nil
	}
	messages, err := s.redis.Raw().XClaim(ctx, &redisgo.XClaimArgs{
		Stream: s.key(stream), Group: group, Consumer: consumer,
		MinIdle: minIdle, Messages: entryIDs,
	}).Result()
	if errors.Is(err, redisgo.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis streams: take %s/%s: %w", stream, group, err)
	}
	return decodeMessages(messages), nil
}

// Release gives entries this consumer will not finish back to the group, so
// another consumer's stale reclaim takes them at once. XCLAIM to the same
// consumer with IDLE sets how long the entry has been idle; nothing else about
// it changes.
func (s *Streams) Release(ctx context.Context, stream, group, consumer string, idle time.Duration, entryIDs ...string) error {
	if len(entryIDs) == 0 {
		return nil
	}
	args := []any{"XCLAIM", s.key(stream), group, consumer, 0}
	for _, id := range entryIDs {
		args = append(args, id)
	}
	args = append(args, "IDLE", idle.Milliseconds(), "JUSTID")
	if err := s.redis.Raw().Do(ctx, args...).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis streams: release %s/%s: %w", stream, group, err)
	}
	return nil
}

// ExpireStream ages out a logical stream nobody will read again, so a
// per-flight queue does not outlive its flight. EnsureGroup lifts the expiry if
// somebody subscribes again.
func (s *Streams) ExpireStream(ctx context.Context, stream string, ttl time.Duration) error {
	if ttl <= 0 {
		return nil
	}
	if err := s.redis.Raw().Expire(ctx, s.key(stream), ttl).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis streams: expire %s: %w", stream, err)
	}
	return nil
}

// Dropped is how many entries were trimmed off a stream since a group last read
// it, that the group had not read: those added since, less those still there.
// Zero for a group that has read nothing yet, which lost nothing it was there
// for.
func (s *Streams) Dropped(ctx context.Context, stream, group string) (int64, error) {
	// The stream first: a read between the two makes the answer too small and
	// never too large.
	info, err := s.redis.Raw().XInfoStream(ctx, s.key(stream)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis streams: inspect %s: %w", stream, err)
	}
	groups, err := s.redis.Raw().XInfoGroups(ctx, s.key(stream)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis streams: inspect the groups of %s: %w", stream, err)
	}
	for _, read := range groups {
		if read.Name == group && read.EntriesRead > 0 {
			return max(info.EntriesAdded-read.EntriesRead-info.Length, 0), nil
		}
	}
	return 0, nil
}

var _ event.Dropper = (*Streams)(nil)

func (s *Streams) Ack(ctx context.Context, stream, group string, entryIDs ...string) error {
	if len(entryIDs) == 0 {
		return nil
	}
	if err := s.redis.Raw().XAck(ctx, s.key(stream), group, entryIDs...).Err(); err != nil {
		return fmt.Errorf("redis streams: ack %s/%s: %w", stream, group, err)
	}
	return nil
}

func decodeStreams(streams []redisgo.XStream) []event.Delivery {
	var deliveries []event.Delivery
	for _, stream := range streams {
		deliveries = append(deliveries, decodeMessages(stream.Messages)...)
	}
	return deliveries
}

// decodeMessages is each entry with the envelope it carries, or with an empty
// one where it carries none that can be read.
//
// An unreadable entry is still delivered, under its entry ID, so the worker
// sets it aside like any other message it cannot use. Failing the read would
// also fail the entries beside it, and because stale work is claimed before new
// work is read, one bad entry would stop its whole group.
func decodeMessages(messages []redisgo.XMessage) []event.Delivery {
	deliveries := make([]event.Delivery, 0, len(messages))
	for _, message := range messages {
		delivery := event.Delivery{EntryID: message.ID}
		var envelope event.Envelope
		if encoded, ok := message.Values["envelope"].(string); ok && json.Unmarshal([]byte(encoded), &envelope) == nil {
			delivery.Event = envelope
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries
}

func decodeFlow(messages []redisgo.XMessage) ([]event.FlowRecord, error) {
	records := make([]event.FlowRecord, 0, len(messages))
	for _, message := range messages {
		stream, _ := message.Values["stream"].(string)
		value, ok := message.Values["envelope"]
		if !ok || stream == "" {
			return nil, fmt.Errorf("redis streams: flow entry %s is incomplete", message.ID)
		}
		var envelope event.Envelope
		if err := json.Unmarshal([]byte(fmt.Sprint(value)), &envelope); err != nil {
			return nil, fmt.Errorf("redis streams: decode flow entry %s: %w", message.ID, err)
		}
		records = append(records, event.FlowRecord{EntryID: message.ID, Stream: stream, Event: envelope})
	}
	return records, nil
}

// StreamStat is what one durable stream looks like from outside: how much is in
// it, and how far behind its readers are.
//
// It exposes a console that is up but not working: entries arriving with nobody
// taking them, or a group whose pending list keeps growing because work is
// claimed and never acknowledged.
type StreamStat struct {
	Stream  string      `json:"stream"`
	Entries int64       `json:"entries"`
	Groups  []GroupStat `json:"groups,omitempty"`
}

// GroupStat is one consumer group's position in a stream.
type GroupStat struct {
	Group string `json:"group"`
	// Pending is work claimed and not yet acknowledged. A few is a console
	// mid-turn; a growing number is work nobody is finishing.
	Pending int64 `json:"pending"`
	// Lag is entries the group has never read.
	Lag       int64 `json:"lag"`
	Consumers int64 `json:"consumers"`
}

// Stats reads the named streams. A stream that does not exist yet is left out
// rather than reported as an error: nothing has been published to it.
func (s *Streams) Stats(ctx context.Context, names ...string) ([]StreamStat, error) {
	stats := make([]StreamStat, 0, len(names))
	for _, name := range names {
		length, err := s.redis.Raw().XLen(ctx, s.key(name)).Result()
		if err != nil {
			if errors.Is(err, redisgo.Nil) {
				continue
			}
			return nil, fmt.Errorf("redis streams: length of %s: %w", name, err)
		}
		if length == 0 {
			continue
		}
		stat := StreamStat{Stream: name, Entries: length}
		groups, err := s.redis.Raw().XInfoGroups(ctx, s.key(name)).Result()
		if err != nil && !errors.Is(err, redisgo.Nil) {
			return nil, fmt.Errorf("redis streams: groups of %s: %w", name, err)
		}
		for _, group := range groups {
			stat.Groups = append(stat.Groups, GroupStat{
				Group: group.Name, Pending: group.Pending,
				Lag: group.Lag, Consumers: group.Consumers,
			})
		}
		stats = append(stats, stat)
	}
	return stats, nil
}

// Tail is the newest entries of a stream, newest last, read without joining a
// consumer group. It lets an operator inspect streams nothing consumes, such as
// dead letters.
func (s *Streams) Tail(ctx context.Context, stream string, count int64) ([]event.Delivery, error) {
	if count <= 0 {
		count = 20
	}
	messages, err := s.redis.Raw().XRevRangeN(ctx, s.key(stream), "+", "-", count).Result()
	if errors.Is(err, redisgo.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis streams: tail of %s: %w", stream, err)
	}
	deliveries := decodeMessages(messages)
	for left, right := 0, len(deliveries)-1; left < right; left, right = left+1, right-1 {
		deliveries[left], deliveries[right] = deliveries[right], deliveries[left]
	}
	return deliveries, nil
}

// journalStub is a large envelope as the journal keeps it: everything that
// identifies it and the turn it belongs to, and the size of the payload in
// place of the payload.
func journalStub(envelope event.Envelope, size int) []byte {
	stub := envelope
	stub.Payload, _ = json.Marshal(map[string]int{"omitted_bytes": size})
	body, err := json.Marshal(stub)
	if err != nil {
		return nil
	}
	return body
}
