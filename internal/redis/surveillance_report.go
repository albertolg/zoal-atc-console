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

// recordReporter keeps the report with the newest observation time. Consumer
// groups can finish deliveries out of order across consoles, so the last write
// is not necessarily the latest report.
var recordReporter = redisgo.NewScript(`
local current = redis.call('HGET', KEYS[1], ARGV[1])
if current then
  -- The time is the last thing in a report as this console writes it, and is
  -- read off its end, without decoding the whole report to find it.
  local seen = string.match(current, '"observed_millis":(%-?%d+)}$')
  if not seen then
    local ok, decoded = pcall(cjson.decode, current)
    if not ok then
      return redis.error_reply('current world report is corrupt')
    end
    seen = decoded['observed_millis'] or 0
  end
  if tonumber(seen) > tonumber(ARGV[2]) then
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

// SurveillanceReportStore holds what each facility's reporters last said, so
// the canonical picture can be derived rather than accumulated.
//
// Every entry expires: a report nobody has refreshed may be of an aircraft that
// has left, and a controller must not be shown traffic that is not there.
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
	filed, err := s.RecordIn(ctx, []string{report.FacilityID}, report, coast)
	if err != nil || len(filed) != 1 {
		return 0, false, err
	}
	return filed[0].Revision, filed[0].Recorded, nil
}

// RecordIn files one report in each of the areas, in one trip to Redis. A
// report is filed in about four areas, and a trip for each cost Redis more than
// the filing did (docs/development/world-facts.md, `internal/surveillance`).
//
// Each area is its own script call, because each area's keys are on their own
// slot. An area that failed is left out of the answer, and the first failure is
// the error.
func (s *SurveillanceReportStore) RecordIn(ctx context.Context, areas []string, report surveillance.Report, coast time.Duration) ([]surveillance.Filing, error) {
	if report.Participant.FlightID == "" {
		return nil, errors.New("redis world: a report needs a facility and a flight")
	}
	for _, area := range areas {
		if strings.TrimSpace(area) == "" {
			return nil, errors.New("redis world: a report needs a facility and a flight")
		}
	}
	current := reporterState{
		Participant:    report.Participant,
		ObservedAt:     report.Participant.ObservedAt,
		ObservedMillis: report.Participant.ObservedAt.UnixMilli(),
	}
	body, err := json.Marshal(current)
	if err != nil {
		return nil, fmt.Errorf("redis world: encode report: %w", err)
	}
	args := []any{
		report.Participant.FlightID,
		strconv.FormatInt(current.ObservedMillis, 10), body,
		(coast * 2).Milliseconds(),
		(24 * time.Hour).Milliseconds(),
		report.Participant.LatitudeDeg, report.Participant.LongitudeDeg, boolField(report.Participant.OnGround),
		reporterSweep.Milliseconds(), reporterGap.Milliseconds(), reporterLeastNM,
	}
	keys := func(area string) []string { return []string{s.reportersKey(area), s.revisionKey(area)} }

	results := make([]*redisgo.Cmd, len(areas))
	pipe := s.redis.Raw().Pipeline()
	for i, area := range areas {
		results[i] = pipe.EvalSha(ctx, recordReporter.Hash(), keys(area), args...)
	}
	_, _ = pipe.Exec(ctx)

	var (
		filed []surveillance.Filing
		first error
	)
	for i, area := range areas {
		result, err := results[i].Int64Slice()
		if redisgo.HasErrorPrefix(err, "NOSCRIPT") {
			// A Redis that has not seen the script: Run sends it.
			result, err = recordReporter.Run(ctx, s.redis.Raw(), keys(area), args...).Int64Slice()
		}
		if err == nil && len(result) != 2 {
			err = errors.New("an invalid result")
		}
		if err != nil {
			if first == nil {
				first = fmt.Errorf("redis world: record %s in %s: %w", report.Participant.FlightID, area, err)
			}
			continue
		}
		filed = append(filed, surveillance.Filing{Area: area, Revision: uint64(result[1]), Recorded: result[0] == 1})
	}
	return filed, first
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
			// The client sends its heading. Where the radar has a track, that
			// is the direction the aircraft is going.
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
