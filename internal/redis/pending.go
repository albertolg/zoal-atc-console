package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	redisgo "github.com/redis/go-redis/v9"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// PendingBefore is every entry of a group's stream that comes before entryID
// and has been delivered and not acknowledged: which consumer holds it, and
// which flight it is about.
//
// It is how two consoles keep one flight's inputs in order. A consumer group
// hands consecutive entries to whichever console reads next, so a pilot's
// readback can reach one console while the reminder timer queued just before
// it is still being decided on another; each console's lanes order only what
// that console holds. The pending list is where the group writes down what
// every console holds, so it is asked rather than a ledger of our own.
//
// An entry's flight is read once and remembered: what is pending is mostly
// the same few dozen entries from one question to the next, and a controller
// input weighs up to 17 KB.
//
// A count of zero or less is every such entry, read a page at a time: the
// earlier input that matters is the newest of them, and a backlog left by a
// console that crash-looped put 1,623 ahead of it.
func (s *Streams) PendingBefore(ctx context.Context, stream, group, entryID string, count int64) ([]atcruntime.PendingInput, error) {
	page := count
	if page <= 0 || page > pendingPage {
		page = pendingPage
	}
	end, err := entryBefore(entryID)
	if err != nil {
		return nil, err
	}
	var pending []redisgo.XPendingExt
	start := "-"
	for {
		read, err := s.redis.Raw().XPendingExt(ctx, &redisgo.XPendingExtArgs{
			Stream: s.key(stream), Group: group, Start: start, End: end, Count: page,
		}).Result()
		if err != nil && !errors.Is(err, redisgo.Nil) {
			return nil, fmt.Errorf("redis streams: pending before %s in %s/%s: %w", entryID, stream, group, err)
		}
		pending = append(pending, read...)
		if int64(len(read)) < page || (count > 0 && int64(len(pending)) >= count) {
			break
		}
		if start, err = entryAfter(read[len(read)-1].ID); err != nil {
			return nil, err
		}
	}
	if count > 0 && int64(len(pending)) > count {
		pending = pending[:count]
	}
	if len(pending) == 0 {
		return nil, nil
	}
	var unknown []string
	for _, entry := range pending {
		if _, ok := s.flights.get(stream, entry.ID); !ok {
			unknown = append(unknown, entry.ID)
		}
	}
	if len(unknown) > 0 {
		pipe := s.redis.Raw().Pipeline()
		reads := make([]*redisgo.XMessageSliceCmd, len(unknown))
		for index, id := range unknown {
			reads[index] = pipe.XRangeN(ctx, s.key(stream), id, id, 1)
		}
		if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
			return nil, fmt.Errorf("redis streams: read pending entries of %s: %w", stream, err)
		}
		for index, id := range unknown {
			messages, err := reads[index].Result()
			if err != nil && !errors.Is(err, redisgo.Nil) {
				return nil, fmt.Errorf("redis streams: read pending entry %s of %s: %w", id, stream, err)
			}
			// Trimmed away: pending in name only, and about nobody.
			flight := ""
			if len(messages) > 0 {
				flight = flightOfMessage(messages[0])
			}
			s.flights.put(stream, id, flight)
		}
	}
	out := make([]atcruntime.PendingInput, 0, len(pending))
	for _, entry := range pending {
		flight, _ := s.flights.get(stream, entry.ID)
		out = append(out, atcruntime.PendingInput{EntryID: entry.ID, Consumer: entry.Consumer, FlightID: flight, Idle: entry.Idle})
	}
	return out, nil
}

// entryBefore and entryAfter are the stream IDs either side of one, for a range
// that leaves it out. Redis writes such a range "(id", which the in-process
// server refuses in XPENDING, so every input of a console with no Redis was
// decided without asking (12 December).
func entryBefore(id string) (string, error) {
	ms, sequence, err := splitEntryID(id)
	if err != nil {
		return "", err
	}
	switch {
	case sequence > 0:
		sequence--
	case ms > 0:
		ms, sequence = ms-1, math.MaxUint64
	}
	return fmt.Sprintf("%d-%d", ms, sequence), nil
}

func entryAfter(id string) (string, error) {
	ms, sequence, err := splitEntryID(id)
	if err != nil {
		return "", err
	}
	if sequence == math.MaxUint64 {
		return fmt.Sprintf("%d-0", ms+1), nil
	}
	return fmt.Sprintf("%d-%d", ms, sequence+1), nil
}

func splitEntryID(id string) (ms, sequence uint64, err error) {
	before, after, _ := strings.Cut(id, "-")
	if ms, err = strconv.ParseUint(before, 10, 64); err == nil && after != "" {
		sequence, err = strconv.ParseUint(after, 10, 64)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("redis streams: entry ID %q: %w", id, err)
	}
	return ms, sequence, nil
}

// flightOfMessage is the flight an entry's envelope names, read without
// decoding its payload.
func flightOfMessage(message redisgo.XMessage) string {
	value, ok := message.Values["envelope"]
	if !ok {
		return ""
	}
	var raw []byte
	switch value := value.(type) {
	case string:
		raw = []byte(value)
	case []byte:
		raw = value
	default:
		return ""
	}
	var envelope struct {
		FlightID string `json:"flight_id"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return ""
	}
	return envelope.FlightID
}

// entryFlights remembers which flight a stream entry is about. Entry IDs are
// unique within a stream and never reused, so an entry's flight never changes; the
// map is dropped whole when it grows past its bound rather than aged.
type entryFlights struct {
	mu      sync.Mutex
	flights map[string]string
}

const entryFlightsBound = 20_000

// pendingPage is how many pending entries one XPENDING reads.
const pendingPage = 256

func (e *entryFlights) get(stream, id string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	flight, ok := e.flights[stream+"\x00"+id]
	return flight, ok
}

func (e *entryFlights) put(stream, id, flight string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.flights == nil || len(e.flights) >= entryFlightsBound {
		e.flights = map[string]string{}
	}
	e.flights[stream+"\x00"+id] = flight
}
