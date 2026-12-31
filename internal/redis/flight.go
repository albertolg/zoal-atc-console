package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// flightLinger is how long a flight stays readable after its last report, or
// after its socket closes if that is later (Keep): long enough to survive a
// reconnect and to investigate a dropped flight, short enough to bound the
// keyspace.
const flightLinger = 30 * time.Minute

// observeFlight refuses an observation older than the one already stored.
// Presence and telemetry are separate streams with separate consumers, and
// nothing orders them against each other, so a slow entry must not overwrite a
// newer position with a stale one.
//
// It answers with the channel the flight was on before, so the caller can move
// it between the lists of who is on each (channelKey), or with observedStale.
var observeFlight = redisgo.NewScript(`
local seen = tonumber(redis.call('HGET', KEYS[1], 'observedAt') or '0')
if seen > tonumber(ARGV[1]) then
  return '` + observedStale + `'
end
local was = redis.call('HGET', KEYS[1], 'frequencyHz') or '0'
redis.call('HSET', KEYS[1],
  'observedAt', ARGV[1], 'frequencyHz', ARGV[2], 'airportId', ARGV[3],
  'callsign', ARGV[4], 'aircraftType', ARGV[5], 'modeS', ARGV[6],
  'lat', ARGV[7], 'lon', ARGV[8], 'altFt', ARGV[9],
  'gsKts', ARGV[10], 'headingDeg', ARGV[11], 'onGround', ARGV[12],
  'squawk', ARGV[13], 'iasKts', ARGV[15], 'pressureAltFt', ARGV[16],
  'pressureAltKnown', ARGV[17], 'cockpit', ARGV[18],
  'vsFpm', ARGV[22])
-- The ground track, as a radar derives it: from where the aircraft was at
-- the last sweep to where it is now, a sweep being at least trackSweepMs.
-- After a gap of trackGapMs there is no track until the next sweep.
local now = tonumber(ARGV[1])
local lat, lon = tonumber(ARGV[7]), tonumber(ARGV[8])
local baseAt = tonumber(redis.call('HGET', KEYS[1], 'trackBaseAt') or '0')
if baseAt == 0 or now - baseAt > tonumber(ARGV[20]) or now < baseAt then
  redis.call('HSET', KEYS[1], 'trackBaseAt', ARGV[1], 'trackBaseLat', ARGV[7], 'trackBaseLon', ARGV[8])
  redis.call('HDEL', KEYS[1], 'groundTrackDeg')
elseif now - baseAt >= tonumber(ARGV[19]) then
  local baseLat = tonumber(redis.call('HGET', KEYS[1], 'trackBaseLat'))
  local baseLon = tonumber(redis.call('HGET', KEYS[1], 'trackBaseLon'))
  local north = (lat - baseLat) * 60
  local east = (lon - baseLon) * 60 * math.cos(math.rad((lat + baseLat) / 2))
  if north * north + east * east >= tonumber(ARGV[21]) ^ 2 then
    redis.call('HSET', KEYS[1], 'groundTrackDeg', tostring(math.deg(math.atan2(east, north)) % 360))
  else
    redis.call('HDEL', KEYS[1], 'groundTrackDeg')
  end
  redis.call('HSET', KEYS[1], 'trackBaseAt', ARGV[1], 'trackBaseLat', ARGV[7], 'trackBaseLon', ARGV[8])
end
redis.call('PEXPIRE', KEYS[1], ARGV[14])
return was
`)

// observedStale is observeFlight's answer for an observation it refused.
const observedStale = "stale"

const (
	// trackSweep is how far apart two reports are for the track between them
	// to be the aircraft's motion rather than the rounding of its position:
	// about one sweep of a terminal radar.
	trackSweep = 4 * time.Second
	// trackGap is how long without a report before the last track is no
	// longer the aircraft's.
	trackGap = 30 * time.Second
	// trackLeastNM is how far an aircraft has to have moved in a sweep to
	// have a direction of travel at all.
	trackLeastNM = 0.01
)

// captureTurn advances the count of turns taken in from an aircraft, and never
// lowers it.
//
// The stream delivers at least once and a reclaimed entry can arrive after a
// newer one, so a lower ordinal is an old turn arriving late. The fence is in
// Redis because two consoles read the same stream.
var captureTurn = redisgo.NewScript(`
local keyedAt = tonumber(ARGV[4])
if keyedAt > 0 and keyedAt > tonumber(redis.call('HGET', KEYS[1], 'keyedAt') or '0') then
  redis.call('HSET', KEYS[1], 'keyedHz', ARGV[3], 'keyedAt', ARGV[4])
end
local seen = tonumber(redis.call('HGET', KEYS[1], 'turnsCaptured') or '0')
local ordinal = tonumber(ARGV[1])
if seen >= ordinal then
  redis.call('PEXPIRE', KEYS[1], ARGV[2])
  return 0
end
redis.call('HSET', KEYS[1], 'turnsCaptured', ARGV[1])
redis.call('PEXPIRE', KEYS[1], ARGV[2])
return 1
`)

// FlightStore is the Redis projection of who is flying and what they are tuned
// to. It stores no connectedness: that is read from the ownership lease.
type FlightStore struct {
	redis  *Client
	linger time.Duration
}

func NewFlightStore(client *Client, linger time.Duration) *FlightStore {
	if linger <= 0 {
		linger = flightLinger
	}
	return &FlightStore{redis: client, linger: linger}
}

func (s *FlightStore) key(flightID string) string { return s.redis.Key("flight", flightID) }
func (s *FlightStore) indexKey() string           { return s.redis.Key("flights") }

// channelKey is the flights last seen tuned to a channel, or keying it, scored
// by when. It exists so that who hears a channel is read without reading every
// flight: with 283 AI aircraft the whole list was read 13 times a second, a
// fifth of the time Redis spent running commands
// (docs/development/routing-and-delivery.md, "Acknowledging"). A flight may be
// on a list it has left, never off one it is on: the record says which.
func (s *FlightStore) channelKey(channel contract.FrequencyHz) string {
	return s.redis.Key("flights", "on", strconv.FormatUint(uint64(channel), 10))
}

// presenceFence refuses a presence write about an older connection than the
// record's. Presence arrives through a consumer group, so a new connection can
// be projected before the old socket's disconnection, and that disconnection
// can also carry the later time. The ownership epoch, which grows with every
// connection a flight is given, orders them. Epoch zero is a write that carries
// no epoch, and is always applied.
const presenceFence = `
local stored = tonumber(redis.call('HGET', KEYS[1], 'epoch') or '0')
local epoch = tonumber(ARGV[1])
if epoch > 0 and epoch < stored then
  return 0
end
`

// openFlight records a connection, unless the record already holds a newer
// one or this connection's own close.
var openFlight = redisgo.NewScript(presenceFence + `
if epoch > 0 and tonumber(redis.call('HGET', KEYS[1], 'closedEpoch') or '0') == epoch then
  return 0
end
redis.call('HSET', KEYS[1], 'id', ARGV[2], 'installationId', ARGV[3],
  'connectedAt', ARGV[4], 'disconnectedAt', '0')
if epoch > 0 then
  redis.call('HSET', KEYS[1], 'epoch', ARGV[1])
end
redis.call('PEXPIRE', KEYS[1], ARGV[5])
redis.call('ZADD', KEYS[2], ARGV[4], ARGV[2])
return 1
`)

// capableFlight records a connection's declared capabilities and language,
// unless a newer connection has opened since.
var capableFlight = redisgo.NewScript(presenceFence + `
redis.call('HSET', KEYS[1], 'capabilities', ARGV[2], 'language', ARGV[3])
return 1
`)

// closeFlight records a connection closing, unless a newer one has opened. It
// raises the fence too, so the same connection's open is refused if it is read
// afterwards.
var closeFlight = redisgo.NewScript(presenceFence + `
redis.call('HSET', KEYS[1], 'disconnectedAt', ARGV[2])
if epoch > 0 then
  redis.call('HSET', KEYS[1], 'epoch', ARGV[1], 'closedEpoch', ARGV[1])
end
return 1
`)

func (s *FlightStore) Opened(ctx context.Context, flightID, installationID string, epoch uint64, at time.Time) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis flight: flight is required")
	}
	err := openFlight.Run(ctx, s.redis.Raw(), []string{s.key(flightID), s.indexKey()},
		epoch, flightID, installationID, millis(at), s.linger.Milliseconds()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight: open %s: %w", flightID, err)
	}
	return nil
}

// Capable records the client's declared capabilities and its pilot's
// language, replacing the last connection's.
func (s *FlightStore) Capable(ctx context.Context, flightID string, epoch uint64, capabilities []string, language contract.Language) error {
	if strings.TrimSpace(flightID) == "" {
		return errors.New("redis flight: flight is required")
	}
	err := capableFlight.Run(ctx, s.redis.Raw(), []string{s.key(flightID)},
		epoch, strings.Join(capabilities, ","), language.Code()).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight: capabilities of %s: %w", flightID, err)
	}
	return nil
}

func (s *FlightStore) Closed(ctx context.Context, flightID string, epoch uint64, at time.Time) error {
	err := closeFlight.Run(ctx, s.redis.Raw(), []string{s.key(flightID)}, epoch, millis(at)).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight: close %s: %w", flightID, err)
	}
	return nil
}

// Keep puts off the expiry of each flight's record, and its ageing off the
// index, as a report would. It creates neither (gateway.FlightRecords).
func (s *FlightStore) Keep(ctx context.Context, flightIDs ...string) error {
	if len(flightIDs) == 0 {
		return nil
	}
	now := float64(time.Now().UnixMilli())
	pipe := s.redis.Raw().Pipeline()
	for _, flightID := range flightIDs {
		pipe.PExpire(ctx, s.key(flightID), s.linger)
		pipe.ZAddArgs(ctx, s.indexKey(), redisgo.ZAddArgs{
			XX: true, GT: true, Members: []redisgo.Z{{Score: now, Member: flightID}},
		})
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis flight: keep %d flights: %w", len(flightIDs), err)
	}
	return nil
}

func (s *FlightStore) Observe(ctx context.Context, o flight.Observation) error {
	if strings.TrimSpace(o.FlightID) == "" || o.ObservedAt.IsZero() {
		return errors.New("redis flight: observation needs a flight and a time")
	}
	was, err := observeFlight.Run(ctx, s.redis.Raw(), []string{s.key(o.FlightID)},
		millis(o.ObservedAt), strconv.FormatUint(uint64(o.ActiveFrequencyHz), 10), o.AirportID,
		o.Callsign, o.AircraftType, o.ModeS,
		o.Ownship.LatitudeDeg, o.Ownship.LongitudeDeg, o.Ownship.AltitudeFtMSL,
		o.Ownship.GroundspeedKts, o.Ownship.HeadingDeg, boolField(o.Ownship.OnGround),
		o.Ownship.SquawkCode, s.linger.Milliseconds(),
		// Controllers read their own aircraft back from this record, so a field
		// not written here is one no controller has.
		o.Ownship.IndicatedAirspeedKts, o.Ownship.PressureAltitudeFt,
		boolField(o.Ownship.PressureAltitudeKnown),
		// What the instruments are set to is one field because it is always
		// read whole. Empty means the cockpit was not reported.
		cockpitField(o.Ownship.Cockpit),
		trackSweep.Milliseconds(), trackGap.Milliseconds(), trackLeastNM,
		o.Ownship.VerticalSpeedFpm,
	).Text()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight: observe %s: %w", o.FlightID, err)
	}
	// Kept out of the script so the indexes and the record can stay in different
	// slots, and sent in one trip. A lost entry only costs a listing.
	seen := redisgo.Z{Score: float64(o.ObservedAt.UnixMilli()), Member: o.FlightID}
	pipe := s.redis.Raw().Pipeline()
	pipe.ZAdd(ctx, s.indexKey(), seen)
	if err == nil && was != observedStale {
		if o.ActiveFrequencyHz != 0 {
			pipe.ZAdd(ctx, s.channelKey(o.ActiveFrequencyHz), seen)
			pipe.PExpire(ctx, s.channelKey(o.ActiveFrequencyHz), s.linger)
		}
		before, _ := strconv.ParseUint(was, 10, 64)
		if before != 0 && contract.FrequencyHz(before) != o.ActiveFrequencyHz {
			pipe.ZRem(ctx, s.channelKey(contract.FrequencyHz(before)), o.FlightID)
		}
	}
	_, _ = pipe.Exec(ctx)
	return nil
}

func (s *FlightStore) Captured(ctx context.Context, flightID string, ordinal uint64, keyed flight.Keyed) error {
	if strings.TrimSpace(flightID) == "" || ordinal == 0 {
		return errors.New("redis flight: a captured turn needs a flight and an ordinal")
	}
	err := captureTurn.Run(ctx, s.redis.Raw(), []string{s.key(flightID)},
		strconv.FormatUint(ordinal, 10), s.linger.Milliseconds(),
		strconv.FormatUint(uint64(keyed.FrequencyHz), 10), keyedMillis(keyed)).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight: capture turn %d for %s: %w", ordinal, flightID, err)
	}
	// A pilot keying a channel is addressable on it, tuned to it or not.
	if keyedMillis(keyed) != 0 {
		pipe := s.redis.Raw().Pipeline()
		pipe.ZAdd(ctx, s.channelKey(keyed.FrequencyHz), redisgo.Z{Score: float64(keyed.At.UnixMilli()), Member: flightID})
		pipe.PExpire(ctx, s.channelKey(keyed.FrequencyHz), s.linger)
		_, _ = pipe.Exec(ctx)
	}
	return nil
}

func (s *FlightStore) Load(ctx context.Context, flightID string) (flight.Record, bool, error) {
	fields, err := s.redis.Raw().HGetAll(ctx, s.key(flightID)).Result()
	if err != nil {
		return flight.Record{}, false, fmt.Errorf("redis flight: load %s: %w", flightID, err)
	}
	if len(fields) == 0 {
		return flight.Record{}, false, nil
	}
	return recordFrom(flightID, fields), true, nil
}

// List reads every flight in one exchange with Redis rather than one each: it
// is asked for every transmission and every call, and a wait on the network per
// flight is seconds of it on a busy day.
func (s *FlightStore) List(ctx context.Context) ([]flight.Record, error) {
	return s.list(ctx, func(string) bool { return true })
}

// ListPilots is List without the aircraft the console flies itself. Their
// records are not read at all: they are most of the flights and none of what
// is asked for.
func (s *FlightStore) ListPilots(ctx context.Context) ([]flight.Record, error) {
	return s.list(ctx, func(flightID string) bool { return !flight.Simulated(flightID) })
}

// ListOn is the flights on a channel's list (channelKey), newest first: every
// flight tuned to it or keying it, and perhaps some that have left.
func (s *FlightStore) ListOn(ctx context.Context, channel contract.FrequencyHz) ([]flight.Record, error) {
	return s.listed(ctx, s.channelKey(channel), func(string) bool { return true })
}

func (s *FlightStore) list(ctx context.Context, wanted func(flightID string) bool) ([]flight.Record, error) {
	return s.listed(ctx, s.indexKey(), wanted)
}

// listed is the records of the flights an index names, newest first.
func (s *FlightStore) listed(ctx context.Context, index string, wanted func(flightID string) bool) ([]flight.Record, error) {
	// Drop what has aged out before reading, so a flight whose record expired
	// does not linger on the index as an empty row forever.
	cutoff := fmt.Sprintf("(%d", time.Now().Add(-s.linger).UnixMilli())
	read := s.redis.Raw().Pipeline()
	read.ZRemRangeByScore(ctx, index, "-inf", cutoff)
	ranged := read.ZRangeArgs(ctx, redisgo.ZRangeArgs{Key: index, Start: 0, Stop: -1, Rev: true})
	if _, err := read.Exec(ctx); err != nil {
		// Nobody listed is not the answer to a list that could not be read.
		return nil, fmt.Errorf("redis flight: list: %w", err)
	}
	ids := ranged.Val()
	ids = slices.DeleteFunc(ids, func(id string) bool { return !wanted(id) })
	if len(ids) == 0 {
		return []flight.Record{}, nil
	}
	pipe := s.redis.Raw().Pipeline()
	loads := make([]*redisgo.MapStringStringCmd, len(ids))
	for i, id := range ids {
		loads[i] = pipe.HGetAll(ctx, s.key(id))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis flight: list: load %d flights: %w", len(ids), err)
	}
	records := make([]flight.Record, 0, len(ids))
	for i, id := range ids {
		// One whose record expired since the index was read is empty.
		if fields := loads[i].Val(); len(fields) > 0 {
			records = append(records, recordFrom(id, fields))
		}
	}
	return records, nil
}

func recordFrom(flightID string, fields map[string]string) flight.Record {
	number := func(key string) float64 {
		value, _ := strconv.ParseFloat(fields[key], 64)
		return value
	}
	channel, _ := strconv.ParseUint(fields["frequencyHz"], 10, 64)
	captured, _ := strconv.ParseUint(fields["turnsCaptured"], 10, 64)
	keyedHz, _ := strconv.ParseUint(fields["keyedHz"], 10, 64)
	return flight.Record{
		TurnsCaptured:     captured,
		KeyedHz:           contract.FrequencyHz(keyedHz),
		KeyedAt:           timeAt(fields["keyedAt"]),
		ID:                flightID,
		InstallationID:    fields["installationId"],
		Callsign:          fields["callsign"],
		AircraftType:      fields["aircraftType"],
		ModeS:             int(number("modeS")),
		ActiveFrequencyHz: contract.FrequencyHz(channel),
		AirportID:         fields["airportId"],
		Capabilities:      splitList(fields["capabilities"]),
		Language:          contract.LanguageOf(fields["language"]),
		ObservedAt:        timeAt(fields["observedAt"]),
		ConnectedAt:       timeAt(fields["connectedAt"]),
		DisconnectedAt:    timeAt(fields["disconnectedAt"]),
		Ownship: contract.AircraftState{
			LatitudeDeg:    number("lat"),
			LongitudeDeg:   number("lon"),
			AltitudeFtMSL:  number("altFt"),
			GroundspeedKts: number("gsKts"),
			HeadingDeg:     number("headingDeg"),
			// The client sends a heading and no track, so the track is derived
			// from successive reports.
			GroundTrackDeg:   number("groundTrackDeg"),
			GroundTrackKnown: fields["groundTrackDeg"] != "",
			VerticalSpeedFpm: number("vsFpm"),
			OnGround:         fields["onGround"] == "1",
			SquawkCode:       int(number("squawk")),
			// The type is stored once on the record and copied to the ownship,
			// where controllers read it.
			AircraftType:          fields["aircraftType"],
			IndicatedAirspeedKts:  number("iasKts"),
			PressureAltitudeFt:    number("pressureAltFt"),
			PressureAltitudeKnown: fields["pressureAltKnown"] == "1",
			Cockpit:               cockpitRead(fields["cockpit"]),
		},
	}
}

func splitList(joined string) []string {
	var out []string
	for part := range strings.SplitSeq(joined, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func millis(at time.Time) string {
	if at.IsZero() {
		return "0"
	}
	return strconv.FormatInt(at.UnixMilli(), 10)
}

func timeAt(value string) time.Time {
	ms, _ := strconv.ParseInt(value, 10, 64)
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func boolField(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func cockpitField(cockpit *contract.Cockpit) string {
	if cockpit == nil {
		return ""
	}
	encoded, err := json.Marshal(cockpit)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func cockpitRead(stored string) *contract.Cockpit {
	if strings.TrimSpace(stored) == "" {
		return nil
	}
	var cockpit contract.Cockpit
	if json.Unmarshal([]byte(stored), &cockpit) != nil {
		return nil
	}
	return &cockpit
}

// keyedMillis is a keyed radio's time for the capture script, zero for none.
func keyedMillis(keyed flight.Keyed) int64 {
	if keyed.FrequencyHz == 0 || keyed.At.IsZero() {
		return 0
	}
	return keyed.At.UnixMilli()
}
