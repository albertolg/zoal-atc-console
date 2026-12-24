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
	// flowBodyLimit is the largest envelope the journal copies whole. The
	// journal is a diagnostic: a larger one is journalled by its identity and
	// size, because the simulator's whole weather file is 481 KB and a copy of
	// every one of them in a second stream is memory spent on nothing.
	flowBodyLimit = 64 << 10
)

// StreamCap is how many entries a stream keeps.
//
// Streams were all capped at 100,000 entries, which bounds a count and not
// memory: at 481 KB a weather file is two hundred times a telemetry frame, and
// on 17 November Redis reached its 4 GB ceiling with 1.3 GB of weather and
// 1.9 GB of controller inputs, refusing every write the live console made. So
// each stream's cap is set by what one of its entries weighs, measured from
// that Redis (TestStreamCapsFitTheMemoryBudget holds the sum), and keeps far
// more than any consumer ever lags by: eight hours of weather at one file
// every ten minutes, and some twelve minutes of a busy field's controller
// inputs for /v1/trace and replay.
//
// Under a busy field's traffic a controller input weighs 12 to 17 KB, not the
// 6 KB measured on 17 November, because a world change carries the traffic
// picture around the aircraft: at Toronto on 27 November, with forty-odd
// aircraft, Delivery's and Ground's inputs reached the old 10,000 cap in forty
// minutes at 130 to 170 MB each, and filled a 1 GB Redis (#1124).
func StreamCap(stream string) int64 {
	switch {
	case stream == "plugin-weather":
		return 50
	case strings.HasPrefix(stream, "controller-input-"):
		if strings.HasSuffix(stream, "-pilot") {
			// Real pilots' own: a few flights rather than a fleet.
			return 2_000
		}
		return 3_000
	case strings.HasPrefix(stream, aiEgressPrefix):
		// An aircraft the console flies reads its egress through the
		// gateway's group and acknowledges each frame at once; nothing reads
		// it again. Sixty of them at twenty thousand frames each was 6 to 8
		// MB a flight. A real pilot's egress keeps the default, because it
		// has to outlast a dropped socket.
		return 500
	case stream == "controller-menu" || stream == "menu-requested":
		// A menu is a projection the next turn replaces; a few thousand is
		// every flight's last several.
		return 2_000
	case stream == "controller-guidance":
		// Guidance is replaced by the next turn's too, and only Ground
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
	// A stream somebody is subscribing to is a stream in use, so any expiry left
	// by ExpireStream is lifted. XADD does not clear a TTL on its own, and a
	// per-flight queue that quietly expired under a live consumer group would
	// take the group and its pending entries with it.
	if err := s.redis.Raw().Persist(ctx, s.key(stream)).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis streams: persist %s: %w", stream, err)
	}
	return nil
}

func (s *Streams) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	if err := envelope.Validate(); err != nil {
		return "", err
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return "", fmt.Errorf("redis streams: encode %s: %w", envelope.ID, err)
	}
	id, err := s.redis.Raw().XAdd(ctx, &redisgo.XAddArgs{
		Stream: s.key(stream), MaxLen: StreamCap(stream), Approx: true,
		Values: map[string]any{"envelope": string(body)},
	}).Result()
	if err != nil {
		return "", fmt.Errorf("redis streams: publish %s to %s: %w", envelope.ID, stream, err)
	}
	// The diagnostic journal is deliberately best-effort. Losing dashboard
	// telemetry must never turn a successfully published authority event into a
	// retry and duplicate the logical work.
	journalled := body
	if len(body) > flowBodyLimit {
		journalled = journalStub(envelope, len(body))
	}
	_, _ = s.redis.Raw().XAdd(ctx, &redisgo.XAddArgs{
		Stream: s.key(flowStream), MaxLen: flowMaxLength, Approx: true,
		Values: map[string]any{"stream": stream, "envelope": string(journalled)},
	}).Result()
	return id, nil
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
// It scans backwards from the newest entry rather than reading an index,
// because there is no index: the journal is one capped stream and a turn's hops
// are minutes apart at worst. Scanning is bounded by scan rather than by the
// stream, so an operator asking about a turn that has already aged out gets an
// empty answer quickly instead of a walk through everything the console has
// ever published.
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
		// The turn's own first event carries the correlation as its ID, so both
		// are matched: a trace that omitted the message everything else points
		// at would be missing its own beginning.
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
// another consumer's stale reclaim takes them at once rather than after idle
// more of waiting. XCLAIM to the same consumer with IDLE sets how long the
// entry has been idle; nothing else about it changes.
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

// ExpireStream ages out a logical stream nobody will read again. It is how a
// per-flight queue stops outliving the flight; a stream still being written to
// simply has the expiry pushed out again by the next publish.
func (s *Streams) ExpireStream(ctx context.Context, stream string, ttl time.Duration) error {
	if ttl <= 0 {
		return nil
	}
	if err := s.redis.Raw().Expire(ctx, s.key(stream), ttl).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis streams: expire %s: %w", stream, err)
	}
	return nil
}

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
// An unreadable entry is still delivered, under its entry ID. It is of no type
// any worker takes, so the worker reading the stream sets it aside as it does
// every other message it cannot use. Failing the read instead failed the
// entries beside it as well, and since stale work is claimed before new work is
// read, one bad entry stopped its whole group until somebody deleted it.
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
// it, and how far behind whoever is reading it has fallen.
//
// This is the shape of the operational question. A console that is working and
// a console that is quietly not both look the same from the outside, and the
// difference between them is here: entries arriving with nobody taking them,
// or a group whose pending list keeps growing because something claims work and
// never acknowledges it.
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

// Stats reads the named streams. A stream that does not exist yet is not an
// error and not reported: nothing has ever been published to it, which is a
// true and unremarkable thing for a console that hosts a subset of components.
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
// consumer group.
//
// It exists for the streams nothing consumes: a dead letter is a message the
// console refused, and refusing it is the end of its journey. Something still
// has to be able to look at one, or the only evidence a facility ever had of
// work it dropped is a number going up.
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
