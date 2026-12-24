package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// recordReporter prevents consumer-group completion order from becoming
// telemetry order. The newest observation timestamp is authoritative even if
// an older stream delivery finishes later on another console instance.
var recordReporter = redisgo.NewScript(`
local current = redis.call('HGET', KEYS[1], ARGV[1])
if current then
  local ok, decoded = pcall(cjson.decode, current)
  if not ok then
    return redis.error_reply('current world report is corrupt')
  end
  if tonumber(decoded['observed_millis'] or 0) > tonumber(ARGV[2]) then
    return {0, tonumber(redis.call('GET', KEYS[2]) or '0')}
  end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[3])
-- The track over the ground, as a radar derives it: from where the aircraft
-- was a sweep ago to where it is now, kept beside the report as
-- "baseMillis,baseLat,baseLon,trackDeg". Airborne only: on the surface the
-- heading is the track, and it is there at once for an aircraft standing still.
local field = ARGV[1] .. '` + trackSuffix + `'
if ARGV[8] == '1' then
  redis.call('HDEL', KEYS[1], field)
else
  local now, lat, lon = tonumber(ARGV[2]), tonumber(ARGV[6]), tonumber(ARGV[7])
  local baseAt, baseLat, baseLon, track = 0, 0, 0, ''
  local stored = redis.call('HGET', KEYS[1], field)
  if stored then
    local a, la, lo, tr = string.match(stored, '^([^,]*),([^,]*),([^,]*),(.*)$')
    baseAt, baseLat, baseLon, track = tonumber(a) or 0, tonumber(la) or 0, tonumber(lo) or 0, tr or ''
  end
  if baseAt == 0 or now - baseAt > tonumber(ARGV[10]) or now < baseAt then
    baseAt, baseLat, baseLon, track = now, lat, lon, ''
  elseif now - baseAt >= tonumber(ARGV[9]) then
    local north = (lat - baseLat) * 60
    local east = (lon - baseLon) * 60 * math.cos(math.rad((lat + baseLat) / 2))
    if north * north + east * east >= tonumber(ARGV[11]) ^ 2 then
      track = tostring(math.deg(math.atan2(east, north)) % 360)
    else
      track = ''
    end
    baseAt, baseLat, baseLon = now, lat, lon
  end
  redis.call('HSET', KEYS[1], field, tostring(baseAt) .. ',' .. tostring(baseLat) .. ',' .. tostring(baseLon) .. ',' .. track)
end
redis.call('PEXPIRE', KEYS[1], ARGV[4])
local revision = redis.call('INCR', KEYS[2])
redis.call('PEXPIRE', KEYS[2], ARGV[5])
return {1, revision}
`)

const (
	// trackSuffix names the field beside a reporter's entry that holds the
	// radar's track of it.
	trackSuffix = "|track"
	// reporterSweep, reporterGap and reporterLeastNM are the radar's sweep,
	// the silence after which its last track is not the aircraft's, and the
	// least movement in a sweep that is a direction of travel: the same as
	// the ownship's (flight.go).
	reporterSweep   = trackSweep
	reporterGap     = trackGap
	reporterLeastNM = trackLeastNM
)

// SurveillanceReportStore holds what each facility's reporters last said, so the canonical
// picture can be derived rather than accumulated.
//
// Every entry expires. A picture assembled from reports nobody has refreshed is
// a picture of aircraft that may have left, and showing a controller traffic
// that is not there is worse than showing them none.
type SurveillanceReportStore struct{ redis *Client }

func NewSurveillanceReportStore(client *Client) *SurveillanceReportStore {
	return &SurveillanceReportStore{redis: client}
}

func (s *SurveillanceReportStore) tag(facilityID string) string {
	sum := sha256.Sum256([]byte(facilityID))
	return "{" + hex.EncodeToString(sum[:]) + "}"
}

func (s *SurveillanceReportStore) reportersKey(facilityID string) string {
	return s.redis.Key("world-reporters", s.tag(facilityID))
}

func (s *SurveillanceReportStore) revisionKey(facilityID string) string {
	return s.redis.Key("world-revision", s.tag(facilityID))
}

// reporterState is one aircraft's report of itself.
type reporterState struct {
	Participant surveillance.Participant `json:"participant"`
	// ObservedAt is the reporter's own clock reading for this report, used to
	// drop entries nobody has refreshed.
	ObservedAt     time.Time `json:"observed_at"`
	ObservedMillis int64     `json:"observed_millis"`
}

func (s *SurveillanceReportStore) Record(ctx context.Context, report surveillance.Report, coast time.Duration) (uint64, bool, error) {
	if strings.TrimSpace(report.FacilityID) == "" || report.Participant.FlightID == "" {
		return 0, false, errors.New("redis world: a report needs a facility and a flight")
	}
	key := s.reportersKey(report.FacilityID)
	current := reporterState{
		Participant:    report.Participant,
		ObservedAt:     report.Participant.ObservedAt,
		ObservedMillis: report.Participant.ObservedAt.UnixMilli(),
	}
	body, err := json.Marshal(current)
	if err != nil {
		return 0, false, fmt.Errorf("redis world: encode report: %w", err)
	}
	result, err := recordReporter.Run(ctx, s.redis.Raw(), []string{key, s.revisionKey(report.FacilityID)},
		report.Participant.FlightID,
		strconv.FormatInt(current.ObservedMillis, 10), body,
		(coast * 2).Milliseconds(),
		(24 * time.Hour).Milliseconds(),
		report.Participant.LatitudeDeg, report.Participant.LongitudeDeg, boolField(report.Participant.OnGround),
		reporterSweep.Milliseconds(), reporterGap.Milliseconds(), reporterLeastNM,
	).Int64Slice()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return 0, false, fmt.Errorf("redis world: record %s: %w", report.Participant.FlightID, err)
	}
	if len(result) != 2 {
		return 0, false, fmt.Errorf("redis world: record %s returned an invalid result", report.Participant.FlightID)
	}
	return uint64(result[1]), result[0] == 1, nil
}

// Due claims an area's next rebuild: SET NX with the interval as its expiry,
// so exactly one caller on any console wins each interval.
func (s *SurveillanceReportStore) Due(ctx context.Context, facilityID string, every time.Duration) (bool, error) {
	won, err := s.redis.Raw().SetNX(ctx, s.redis.Key("world-rebuild", s.tag(facilityID)), "1", every).Result()
	if err != nil {
		return false, fmt.Errorf("redis world: claim rebuild of %s: %w", facilityID, err)
	}
	return won, nil
}

// Participants is every live reporter in an area.
func (s *SurveillanceReportStore) Participants(ctx context.Context, facilityID string, now time.Time, coast time.Duration) ([]surveillance.Participant, error) {
	return s.facility(ctx, s.reportersKey(facilityID), now, coast)
}

// facility reads every live reporter and drops the ones that have coasted out.
func (s *SurveillanceReportStore) facility(ctx context.Context, key string, now time.Time, coast time.Duration) ([]surveillance.Participant, error) {
	entries, err := s.redis.Raw().HGetAll(ctx, key).Result()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return nil, fmt.Errorf("redis world: read facility: %w", err)
	}
	var (
		participants []surveillance.Participant
		expired      []string
	)
	for flightID, body := range entries {
		if strings.HasSuffix(flightID, trackSuffix) {
			continue
		}
		var state reporterState
		if err := json.Unmarshal([]byte(body), &state); err != nil {
			expired = append(expired, flightID)
			continue
		}
		if now.Sub(state.ObservedAt) > coast {
			expired = append(expired, flightID, flightID+trackSuffix)
			continue
		}
		if track, known := radarTrack(entries[flightID+trackSuffix]); known && !state.Participant.OnGround {
			// The client sends its heading; where the radar has a track,
			// the track is where the aircraft is going (#1116).
			state.Participant.GroundTrackDeg = track
		}
		participants = append(participants, state.Participant)
	}
	if len(expired) > 0 {
		_ = s.redis.Raw().HDel(ctx, key, expired...).Err()
	}
	return participants, nil
}

// radarTrack is the track kept beside a reporter's entry, where a sweep has
// given it one.
func radarTrack(stored string) (float64, bool) {
	parts := strings.SplitN(stored, ",", 4)
	if len(parts) != 4 || strings.TrimSpace(parts[3]) == "" {
		return 0, false
	}
	track, err := strconv.ParseFloat(parts[3], 64)
	if err != nil {
		return 0, false
	}
	return track, true
}
