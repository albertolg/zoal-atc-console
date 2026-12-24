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
	// conversationTTL outlives a flight rather than a connection. A pilot who
	// reconnects mid-taxi expects to find what they were already told, and a
	// facility does not need yesterday's. Twelve hours was shorter than a
	// long-haul flight, whose chat window would have emptied in the air, so it is
	// the controller state's bound: the record of what was said lasts as long as
	// the controllers that said it remember the flight.
	conversationTTL = controllerStateTTL
	// conversationDepth bounds one flight's record. A long flight says a great
	// deal and a panel renders the recent end of it; keeping everything would
	// make the read grow without bound for a view nobody scrolls to.
	conversationDepth = 250
)

// ConversationStore keeps one ordered record per flight.
//
// A list rather than a stream: this is read whole and from the end, never
// consumed, and nothing recovers work from it. Appending is guarded by a set of
// entry IDs so a redelivered transcript or outcome adds nothing — at-least-once
// delivery would otherwise show a pilot the same clearance twice, and they have
// no way to tell a duplicate from a repetition.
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
// trims and refreshes both keys together. In one round trip because the
// duplicate check and the append have to be one decision: two consoles reading
// the same outcome would otherwise both see "not present" and both write.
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
	// taking the tail first could return the pilot line while excluding the ATC
	// answer that is chronologically newer within that turn.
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
			// One unreadable line is not a reason to show the pilot none of
			// them. It was written by an older console with a different shape,
			// which is exactly the case the record has to survive.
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

// sinceScript moves the mark the new flight's record begins at. Only forwards:
// an older session's end, delivered again after a newer one, must not let that
// session's late lines back in.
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
// the new one begins. The seen set is kept, so a redelivered line from the old
// flight still counts as recorded, and the mark drops one from before it that
// is only now being processed — a controller's answer committed just before the
// pilot pressed "new flight" would otherwise open the next flight's chat.
//
// Lines from after it stay. The end of a session and the words said since
// arrive on their own streams, so the new flight's first call can be in the
// record already, and the seen set would keep it from ever being written again.
func (s *ConversationStore) Clear(ctx context.Context, flightID string, from time.Time) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis conversation: flight is required")
	}
	// The mark first: once it stands, nothing older can be added behind the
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
		// One that cannot be read is an older console's, so an older flight's.
		if json.Unmarshal([]byte(value), &entry) != nil || entry.At.UnixMilli() < from.UnixMilli() {
			pipe.LRem(ctx, s.key(flightID), 0, value)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis conversation: clear for %s: %w", flightID, err)
	}
	return nil
}
