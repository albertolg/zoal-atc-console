package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
)

const (
	// conversationTTL outlives a flight rather than a connection, so a pilot
	// who reconnects finds what they were already told. It matches the
	// controller state's lifetime: the record of what was said lasts as long as
	// the controllers that said it remember the flight, including on a long
	// haul.
	conversationTTL = controllerStateTTL
	// conversationDepth bounds one flight's record. A panel renders only the
	// recent end of it, and keeping everything would make each read grow
	// without bound.
	conversationDepth = 250
)

// ConversationStore keeps one ordered record per flight.
//
// It is a list rather than a stream because it is read whole, never consumed,
// and nothing recovers work from it. Appending is guarded by a set of entry
// IDs, so a transcript or outcome delivered twice is shown to the pilot once.
type ConversationStore struct {
	redis *Client
	ttl   time.Duration
}

func NewConversationStore(client *Client, ttl time.Duration) *ConversationStore {
	if ttl <= 0 {
		ttl = conversationTTL
	}
	return &ConversationStore{redis: client, ttl: ttl}
}

func (s *ConversationStore) key(flightID string) string {
	return s.redis.Key("conversation", flightID)
}

func (s *ConversationStore) seenKey(flightID string) string {
	return s.redis.Key("conversation-seen", flightID)
}

func (s *ConversationStore) sinceKey(flightID string) string {
	return s.redis.Key("conversation-since", flightID)
}

// appendScript adds one entry only if its ID has not been recorded before, then
// trims and refreshes both keys. The duplicate check and the append are one
// script so two consoles reading the same outcome cannot both write it.
var appendScript = redisgo.NewScript(`
local since = redis.call('GET', KEYS[3])
if since and tonumber(ARGV[5]) < tonumber(since) then
  return 0
end
local seen = redis.call('SADD', KEYS[2], ARGV[1])
if seen == 0 then
  return 0
end
redis.call('RPUSH', KEYS[1], ARGV[2])
redis.call('LTRIM', KEYS[1], -tonumber(ARGV[3]), -1)
redis.call('PEXPIRE', KEYS[1], ARGV[4])
redis.call('PEXPIRE', KEYS[2], ARGV[4])
return 1
`)

func (s *ConversationStore) Append(ctx context.Context, flightID, entryID string, entry conversation.Entry) error {
	if strings.TrimSpace(flightID) == "" || strings.TrimSpace(entryID) == "" {
		return errors.New("redis conversation: flight and entry id are required")
	}
	if err := entry.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("redis conversation: encode entry: %w", err)
	}
	err = appendScript.Run(ctx, s.redis.Raw(),
		[]string{s.key(flightID), s.seenKey(flightID), s.sinceKey(flightID)},
		entryID, string(body), conversationDepth, s.ttl.Milliseconds(), entry.At.UnixMilli()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis conversation: append for %s: %w", flightID, err)
	}
	return nil
}

func (s *ConversationStore) Read(ctx context.Context, flightID string, limit int) ([]conversation.Entry, error) {
	if strings.TrimSpace(flightID) == "" {
		return nil, errors.New("redis conversation: flight is required")
	}
	if limit <= 0 || limit > conversationDepth {
		limit = conversationDepth
	}
	// Read the bounded record before applying the caller's limit. Independent
	// transcript and outcome workers may append one turn in either order, so
	// taking the tail first could return the pilot's line without the
	// chronologically newer answer to it.
	values, err := s.redis.Raw().LRange(ctx, s.key(flightID), 0, -1).Result()
	if errors.Is(err, redisgo.Nil) {
		return []conversation.Entry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis conversation: read for %s: %w", flightID, err)
	}
	entries := make([]conversation.Entry, 0, len(values))
	for _, value := range values {
		var entry conversation.Entry
		if err := json.Unmarshal([]byte(value), &entry); err != nil {
			// Skip a line that cannot be read, such as one written by a console
			// of another build, rather than hide the whole record.
			continue
		}
		entries = append(entries, entry)
	}
	entries = conversation.Chronological(entries)
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return entries, nil
}

// sinceScript moves the mark the new flight's record begins at. It only moves
// forwards: an older session's end delivered late must not let that session's
// lines back in.
var sinceScript = redisgo.NewScript(`
local since = redis.call('GET', KEYS[1])
if since and tonumber(since) > tonumber(ARGV[1]) then
  redis.call('PEXPIRE', KEYS[1], ARGV[2])
  return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

// Clear drops what was said in one flight's record before from, and marks where
// the new one begins. The seen set is kept so a redelivered line from the old
// flight still counts as recorded, and the mark refuses an old line that is
// only now being processed.
//
// Lines from after it stay. The end of a session and the words said since
// arrive on their own streams, so the new flight's first call can already be in
// the record, and the seen set would keep it from being written again.
func (s *ConversationStore) Clear(ctx context.Context, flightID string, from time.Time) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis conversation: flight is required")
	}
	// Set the mark first: once it stands, nothing older can be added behind the
	// read below.
	err := sinceScript.Run(ctx, s.redis.Raw(), []string{s.sinceKey(flightID)},
		from.UnixMilli(), s.ttl.Milliseconds()).Err()
	if err != nil {
		return fmt.Errorf("redis conversation: mark a new flight for %s: %w", flightID, err)
	}
	values, err := s.redis.Raw().LRange(ctx, s.key(flightID), 0, -1).Result()
	if err != nil {
		return fmt.Errorf("redis conversation: clear for %s: %w", flightID, err)
	}
	pipe := s.redis.Raw().TxPipeline()
	for _, value := range values {
		var entry conversation.Entry
		// An unreadable line is treated as belonging to the older flight.
		if json.Unmarshal([]byte(value), &entry) != nil || entry.At.UnixMilli() < from.UnixMilli() {
			pipe.LRem(ctx, s.key(flightID), 0, value)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis conversation: clear for %s: %w", flightID, err)
	}
	return nil
}
