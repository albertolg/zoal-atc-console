package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// flightLinger is how long a flight stays readable after its last report, or
// after its socket closes if that is later (Keep). Long
// enough to survive a reconnect and to still be there when somebody goes
// looking for why it dropped, short enough that the keyspace is bounded.
const flightLinger = 30 * time.Minute

// observeFlight refuses an observation older than the one already stored.
// Presence and telemetry are separate streams with separate consumers, and
// nothing orders them against each other, so a slow entry must not overwrite a
// newer position with a stale one.
var observeFlight = redisgo.NewScript(`
local seen = tonumber(redis.call('HGET', KEYS[1], 'observedAt') or '0')
if seen > tonumber(ARGV[1]) then
  return 0
end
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
return 1
`)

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
// The audio stream delivers at least once and a reclaimed entry can arrive
// after a newer one, so a lower ordinal is an old turn arriving late rather
// than the aircraft un-saying something. Fencing here rather than in the
// projector keeps it right across instances: two consoles reading the same
// stream must not be able to walk the count backwards between them.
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

// Presence reaches the projection through a consumer group, so with two
// consoles a pilot reconnecting to the other console can have its new
// connection projected before the old socket's disconnection — which, when a
// reconnect supersedes a silent socket, is also later on the clock than the
// new connection. So each presence write is fenced on the connection's
// ownership epoch, which grows with every connection a flight is given: a
// write about an older connection than the record's is refused. Epoch zero is
// a write from before epochs were carried, and is applied as it always was.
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

// closeFlight records a connection closing, unless a newer one has opened.
// It is the connection's last word, so it raises the fence too: the open of
// the same connection, read after it, is refused.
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
	err := observeFlight.Run(ctx, s.redis.Raw(), []string{s.key(o.FlightID)},
		millis(o.ObservedAt), strconv.FormatUint(uint64(o.ActiveFrequencyHz), 10), o.AirportID,
		o.Callsign, o.AircraftType, o.ModeS,
		o.Ownship.LatitudeDeg, o.Ownship.LongitudeDeg, o.Ownship.AltitudeFtMSL,
		o.Ownship.GroundspeedKts, o.Ownship.HeadingDeg, boolField(o.Ownship.OnGround),
		o.Ownship.SquawkCode, s.linger.Milliseconds(),
		// Everything a controller is told about its own aircraft comes back
		// out of this record, so a field not written here is a field no
		// controller has. Indicated airspeed and the pressure altitude were
		// projected and then dropped: no speed was ever assigned because no
		// controller could see how fast anybody was going, and a flight level
		// was still compared with the geometric altitude after the plugin
		// started sending the pressure one.
		o.Ownship.IndicatedAirspeedKts, o.Ownship.PressureAltitudeFt,
		boolField(o.Ownship.PressureAltitudeKnown),
		// What the instruments are set to, as one field: it travels whole and
		// is read whole, and an empty one is a cockpit nobody reported.
		cockpitField(o.Ownship.Cockpit),
		trackSweep.Milliseconds(), trackGap.Milliseconds(), trackLeastNM,
		o.Ownship.VerticalSpeedFpm,
	).Err()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis flight: observe %s: %w", o.FlightID, err)
	}
	// Kept out of the script so the index and the record stay in different
	// slots without a hash tag; a lost index entry costs a listing, not a fact.
	_ = s.redis.Raw().ZAdd(ctx, s.indexKey(),
		redisgo.Z{Score: float64(o.ObservedAt.UnixMilli()), Member: o.FlightID}).Err()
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
	return nil
}

func (s *FlightStore) Load(ctx context.Context, flightID string) (flight.Record, bool, error) {
	fields, err := s.redis.Raw().HGetAll(ctx, s.key(flightID)).Result()
	if errors.Is(err, redisgo.Nil) || len(fields) == 0 {
		return flight.Record{}, false, nil
	}
	if err != nil {
		return flight.Record{}, false, fmt.Errorf("redis flight: load %s: %w", flightID, err)
	}
	return recordFrom(flightID, fields), true, nil
}

func (s *FlightStore) List(ctx context.Context) ([]flight.Record, error) {
	// Drop what has aged out before reading, so a flight whose record expired
	// does not linger on the index as an empty row forever.
	cutoff := fmt.Sprintf("(%d", time.Now().Add(-s.linger).UnixMilli())
	_ = s.redis.Raw().ZRemRangeByScore(ctx, s.indexKey(), "-inf", cutoff).Err()

	ids, err := s.redis.Raw().ZRangeArgs(ctx, redisgo.ZRangeArgs{
		Key: s.indexKey(), Start: 0, Stop: -1, Rev: true,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("redis flight: list: %w", err)
	}
	records := make([]flight.Record, 0, len(ids))
	for _, id := range ids {
		record, found, err := s.Load(ctx, id)
		if err != nil {
			return nil, err
		}
		if found {
			records = append(records, record)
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
			// Derived here, from the reports, the way a radar derives it:
			// the client sends a heading and no track.
			GroundTrackDeg:   number("groundTrackDeg"),
			GroundTrackKnown: fields["groundTrackDeg"] != "",
			VerticalSpeedFpm: number("vsFpm"),
			OnGround:         fields["onGround"] == "1",
			SquawkCode:       int(number("squawk")),
			// The type is the flight's, said once on the record; the ownship
			// carries it too because that is where a controller reads it.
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
