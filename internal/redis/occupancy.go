package redis

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// occupyChannel is a Lua script that takes KEYS[1], ARGV[1]=holder,
// ARGV[2]=until ms, ARGV[3]=now ms (time.Now().UnixMilli() from Go),
// ARGV[4]=gap ms (frequency.Gap.Milliseconds()), ARGV[5]=the site. It HSETs
// the holder to "<until>|<site>",
// then computes ttl = until + gap - now; if ttl < 1 then ttl = 1; it reads
// PTTL of the key and sets PEXPIRE ttl only when the current PTTL is < ttl
// (PTTL returns -1 for no expiry, -2 for missing).
var occupyChannel = redisgo.NewScript(`
local key = KEYS[1]
local holder = ARGV[1]
local until_ms = tonumber(ARGV[2])
local now_ms = tonumber(ARGV[3])
local gap_ms = tonumber(ARGV[4])

redis.call('HSET', key, holder, ARGV[2] .. '|' .. ARGV[5])

local ttl = until_ms + gap_ms - now_ms
if ttl < 1 then ttl = 1 end

local current_ttl = redis.call('PTTL', key)
if current_ttl == -1 or current_ttl == -2 or current_ttl < ttl then
    redis.call('PEXPIRE', key, ttl)
end
return 1
`)

// recordClaim keeps the history Busy reads (#1094). KEYS[1] is the channel's
// claims as a sorted set, member "<site>|<holder>|<from ms>|<until ms>" scored
// by its start; KEYS[2] is a hash of each holder's latest claim,
// "<from>:<until>:<site>". ARGV: holder, until ms, now ms, how long history is
// kept in ms, site. A holder's
// earlier claim still running is cut off at now, because one holder holds one
// claim at a time; a claim ending at or before now is not kept.
var recordClaim = redisgo.NewScript(`
local holder = ARGV[1]
local until_ms = ARGV[2]
local now_ms = ARGV[3]
local keep_ms = tonumber(ARGV[4])

local prev = redis.call('HGET', KEYS[2], holder)
if prev then
    local from, ends = string.match(prev, '^(%d+):(%d+)')
    local site = string.match(prev, '^%d+:%d+:(.*)$')
    local said = site and (site .. '|' .. holder) or holder
    if from and tonumber(ends) > tonumber(now_ms) then
        redis.call('ZREM', KEYS[1], said .. '|' .. from .. '|' .. ends)
        if tonumber(now_ms) > tonumber(from) then
            redis.call('ZADD', KEYS[1], from, said .. '|' .. from .. '|' .. now_ms)
        end
        redis.call('HSET', KEYS[2], holder, from .. ':' .. now_ms .. (site and (':' .. site) or ''))
    end
end
if until_ms ~= '' and tonumber(until_ms) > tonumber(now_ms) then
    redis.call('ZADD', KEYS[1], now_ms, ARGV[5] .. '|' .. holder .. '|' .. now_ms .. '|' .. until_ms)
    redis.call('HSET', KEYS[2], holder, now_ms .. ':' .. until_ms .. ':' .. ARGV[5])
end
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', tonumber(now_ms) - keep_ms)
redis.call('PEXPIRE', KEYS[1], keep_ms)
redis.call('PEXPIRE', KEYS[2], keep_ms)
return 1
`)

// historyKept is how long a channel's claims are kept for Busy: the longest
// window staffing reads, ten minutes, and a claim that began before it.
const historyKept = 15 * time.Minute

// longestClaim is how far before a window Busy looks for a claim still
// running into it. No transmission on a channel lasts longer.
const longestClaim = 2 * time.Minute

// OccupancyStore is frequency.Occupancy over Redis: one hash per channel,
// key("frequency", "busy", <hz>), holder -> the Unix milliseconds its claim
// ends and where it is made, "<until>|<site>". The key expires when its latest claim has ended plus frequency.Gap,
// so a console that dies holding a channel never silences it.
type OccupancyStore struct {
	redis *Client
}

func NewOccupancyStore(client *Client) *OccupancyStore { return &OccupancyStore{redis: client} }

// Occupy sets holder's end to until (HSET) and extends the key's expiry to
// until + Gap if that is later than its current one (a Lua script, so two
// consoles cannot shorten each other's). An until at or before now is
// recorded and expires at once.
func (s *OccupancyStore) Occupy(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, holder string, until time.Time) error {
	key := s.redis.Key("frequency", "busy", strconv.FormatInt(int64(channel), 10))
	untilMs := until.UnixMilli()
	nowMs := time.Now().UnixMilli()
	gapMs := frequency.Gap.Milliseconds()

	_, err := occupyChannel.Run(ctx, s.redis.Raw(), []string{key}, holder, untilMs, nowMs, gapMs, site.String()).Result()
	if err != nil {
		return fmt.Errorf("redis occupancy: occupy channel %d for holder %s: %w", channel, holder, err)
	}
	return s.record(ctx, channel, site, holder, strconv.FormatInt(untilMs, 10), nowMs)
}

// record keeps a claim, or the end of one (until ""), in the channel's history.
func (s *OccupancyStore) record(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, holder, until string, nowMs int64) error {
	hz := strconv.FormatInt(int64(channel), 10)
	keys := []string{s.redis.Key("frequency", "load", hz), s.redis.Key("frequency", "load-latest", hz)}
	_, err := recordClaim.Run(ctx, s.redis.Raw(), keys, holder, until,
		strconv.FormatInt(nowMs, 10), historyKept.Milliseconds(), site.String()).Result()
	if err != nil {
		return fmt.Errorf("redis occupancy: record claim on channel %d for holder %s: %w", channel, holder, err)
	}
	return nil
}

// Busy is frequency.Load: the union of the claims kept for the channel
// in range of site, clipped to [now-window, now].
func (s *OccupancyStore) Busy(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, window time.Duration, now time.Time) (float64, error) {
	key := s.redis.Key("frequency", "load", strconv.FormatInt(int64(channel), 10))
	from := now.Add(-window)
	members, err := s.redis.Raw().ZRangeArgs(ctx, redisgo.ZRangeArgs{
		Key: key, ByScore: true,
		Start: strconv.FormatInt(from.Add(-longestClaim).UnixMilli(), 10), Stop: "+inf",
	}).Result()
	if err != nil {
		return 0, fmt.Errorf("redis occupancy: load on channel %d: %w", channel, err)
	}
	intervals := make([]frequency.Interval, 0, len(members))
	for _, member := range members {
		at, claim := splitSite(member)
		if in, ok := claimInterval(claim); ok && site.Reaches(at, channel) {
			intervals = append(intervals, in)
		}
	}
	return frequency.BusyFraction(intervals, from, now), nil
}

// Waited is frequency.Waits: one entry per transmission in the channel's
// sorted set key("frequency", "wait", <hz>), member "<site>|<id>|<wait ms>" scored by
// when it went out, kept as long as the claims are. A transmission recorded
// twice, as a reclaimed one is, is read as one (WaitedFor).
func (s *OccupancyStore) Waited(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, id string, at time.Time, wait time.Duration) error {
	key := s.redis.Key("frequency", "wait", strconv.FormatInt(int64(channel), 10))
	if wait < 0 {
		wait = 0
	}
	member := site.String() + "|" + id + "|" + strconv.FormatInt(wait.Milliseconds(), 10)
	pipe := s.redis.Raw().TxPipeline()
	pipe.ZAdd(ctx, key, redisgo.Z{Score: float64(at.UnixMilli()), Member: member})
	pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(at.Add(-historyKept).UnixMilli(), 10))
	pipe.PExpire(ctx, key, historyKept)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis occupancy: record a wait on channel %d: %w", channel, err)
	}
	return nil
}

// WaitedFor is frequency.Load's Waited: the 95th percentile of the waits
// recorded in range of site in [now-window, now], and how many there were.
func (s *OccupancyStore) WaitedFor(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, window time.Duration, now time.Time) (time.Duration, int, error) {
	key := s.redis.Key("frequency", "wait", strconv.FormatInt(int64(channel), 10))
	members, err := s.redis.Raw().ZRangeArgs(ctx, redisgo.ZRangeArgs{
		Key: key, ByScore: true,
		Start: strconv.FormatInt(now.Add(-window).UnixMilli(), 10), Stop: strconv.FormatInt(now.UnixMilli(), 10),
	}).Result()
	if err != nil {
		return 0, 0, fmt.Errorf("redis occupancy: waits on channel %d: %w", channel, err)
	}
	// One wait per transmission: a reclaimed one recorded again, with a
	// wait measured again, counts once, at the latest it was recorded.
	byID := make(map[string]time.Duration, len(members))
	for _, member := range members {
		from, member := splitSite(member)
		if !site.Reaches(from, channel) {
			continue
		}
		at := strings.LastIndexByte(member, '|')
		if at < 0 {
			continue
		}
		ms, err := strconv.ParseInt(member[at+1:], 10, 64)
		if err != nil {
			continue
		}
		byID[member[:at]] = time.Duration(ms) * time.Millisecond
	}
	waits := make([]time.Duration, 0, len(byID))
	for _, wait := range byID {
		waits = append(waits, wait)
	}
	return frequency.P95(waits), len(waits), nil
}

// splitSite reads the site a member begins with, and the rest of it. One
// written before members had a site is all rest, at a place not known.
func splitSite(member string) (frequency.Site, string) {
	if written, rest, found := strings.Cut(member, "|"); found {
		if site, ok := frequency.ParseSite(written); ok {
			return site, rest
		}
	}
	return frequency.Site{}, member
}

// claimInterval reads "<holder>|<from>|<until>" from the right, because a
// holder is a flight ID or a station and may hold anything.
func claimInterval(member string) (frequency.Interval, bool) {
	last := strings.LastIndexByte(member, '|')
	if last < 0 {
		return frequency.Interval{}, false
	}
	middle := strings.LastIndexByte(member[:last], '|')
	if middle < 0 {
		return frequency.Interval{}, false
	}
	from, errFrom := strconv.ParseInt(member[middle+1:last], 10, 64)
	until, errUntil := strconv.ParseInt(member[last+1:], 10, 64)
	if errFrom != nil || errUntil != nil || until <= from {
		return frequency.Interval{}, false
	}
	return frequency.Interval{From: time.UnixMilli(from), Until: time.UnixMilli(until)}, true
}

// Release removes holder's claim (HDEL).
func (s *OccupancyStore) Release(ctx context.Context, channel contract.FrequencyHz, holder string) error {
	key := s.redis.Key("frequency", "busy", strconv.FormatInt(int64(channel), 10))
	_, err := s.redis.Raw().HDel(ctx, key, holder).Result()
	if err != nil {
		return fmt.Errorf("redis occupancy: release channel %d for holder %s: %w", channel, holder, err)
	}
	return s.record(ctx, channel, frequency.Site{}, holder, "", time.Now().UnixMilli())
}

// QuietFrom reads every claim (HGETALL) and returns max(now, latest end in
// range of site + Gap). Unparseable entries are ignored.
func (s *OccupancyStore) QuietFrom(ctx context.Context, channel contract.FrequencyHz, site frequency.Site, now time.Time, except ...string) (time.Time, error) {
	key := s.redis.Key("frequency", "busy", strconv.FormatInt(int64(channel), 10))
	result, err := s.redis.Raw().HGetAll(ctx, key).Result()
	if err != nil {
		return now, fmt.Errorf("redis occupancy: quiet from channel %d: %w", channel, err)
	}

	latest := int64(0)
	for holder, value := range result {
		if frequency.Excepted(holder, except) {
			continue
		}
		// A claim written before claims had a site is at a place not known.
		ends, written, _ := strings.Cut(value, "|")
		if at, ok := frequency.ParseSite(written); ok && !site.Reaches(at, channel) {
			continue
		}
		untilMs, err := strconv.ParseInt(ends, 10, 64)
		if err != nil {
			// Ignore unparseable entries
			continue
		}
		if untilMs > latest {
			latest = untilMs
		}
	}

	if latest == 0 {
		return now, nil
	}

	quietTime := time.UnixMilli(latest).Add(frequency.Gap)
	if quietTime.After(now) {
		return quietTime, nil
	}
	return now, nil
}

var (
	_ frequency.Occupancy = (*OccupancyStore)(nil)
	_ frequency.Load      = (*OccupancyStore)(nil)
)
