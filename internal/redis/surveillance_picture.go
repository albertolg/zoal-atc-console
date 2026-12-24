package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

const defaultPictureTTL = 2 * time.Minute

// savePicture makes the revision the fencing token for a facility projection.
// Consumer-group workers can finish out of order; the slower one must not put
// an older view back after a newer view is already visible.
var savePicture = redisgo.NewScript(`
local current = redis.call('GET', KEYS[1])
if current then
  local ok, decoded = pcall(cjson.decode, current)
  if not ok or not decoded['revision'] then
    return redis.error_reply('current surveillance picture is corrupt')
  end
  if tonumber(decoded['revision']) > tonumber(ARGV[1]) then
    return 0
  end
end
redis.call('SET', KEYS[1], ARGV[2], 'PX', ARGV[3])
return 1
`)

// SurveillancePictureStore holds the newest fused picture of each area. A
// picture older than the one that stands is refused.
type SurveillancePictureStore struct {
	redis *Client
	ttl   time.Duration
}

func NewSurveillancePictureStore(client *Client, ttl time.Duration) *SurveillancePictureStore {
	if ttl <= 0 {
		ttl = defaultPictureTTL
	}
	return &SurveillancePictureStore{redis: client, ttl: ttl}
}

func (s *SurveillancePictureStore) indexKey() string { return s.redis.Key("surveillance", "pictures") }

func (s *SurveillancePictureStore) pictureKey(facilityID string) string {
	sum := sha256.Sum256([]byte(facilityID))
	return s.redis.Key("surveillance", "picture", hex.EncodeToString(sum[:]))
}

func (s *SurveillancePictureStore) SavePicture(ctx context.Context, picture surveillance.Picture) (bool, error) {
	if err := picture.Validate(); err != nil {
		return false, err
	}
	body, err := json.Marshal(picture)
	if err != nil {
		return false, fmt.Errorf("redis surveillance: encode %s: %w", picture.FacilityID, err)
	}
	stored, err := savePicture.Run(ctx, s.redis.Raw(), []string{s.pictureKey(picture.FacilityID)},
		picture.Revision, body, s.ttl.Milliseconds()).Int()
	if err != nil {
		return false, fmt.Errorf("redis surveillance: save %s: %w", picture.FacilityID, err)
	}
	// The index is deliberately outside the single-key fencing script so the
	// projection remains Redis Cluster compatible. Losing this write costs one
	// dashboard listing, never the authoritative per-facility picture.
	if err := s.redis.Raw().SAdd(ctx, s.indexKey(), picture.FacilityID).Err(); err != nil {
		return false, fmt.Errorf("redis surveillance: index %s: %w", picture.FacilityID, err)
	}
	return stored == 1, nil
}

// Picture reads one facility, for a component reasoning about that facility
// rather than displaying all of them.
func (s *SurveillancePictureStore) Picture(ctx context.Context, facilityID string) (surveillance.Picture, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.pictureKey(facilityID)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return surveillance.Picture{}, false, nil
	}
	if err != nil {
		return surveillance.Picture{}, false, fmt.Errorf("redis surveillance: load %s: %w", facilityID, err)
	}
	var picture surveillance.Picture
	if err := json.Unmarshal(body, &picture); err != nil {
		return surveillance.Picture{}, false, fmt.Errorf("redis surveillance: corrupt %s picture: %w", facilityID, err)
	}
	picture.Tracks = picture.SortedTracks()
	return picture, true, nil
}

func (s *SurveillancePictureStore) Pictures(ctx context.Context) ([]surveillance.Picture, error) {
	facilities, err := s.redis.Raw().SMembers(ctx, s.indexKey()).Result()
	if err != nil {
		return nil, fmt.Errorf("redis surveillance: list facilities: %w", err)
	}
	var pictures []surveillance.Picture
	for _, facilityID := range facilities {
		body, err := s.redis.Raw().Get(ctx, s.pictureKey(facilityID)).Bytes()
		if errors.Is(err, redisgo.Nil) {
			_ = s.redis.Raw().SRem(ctx, s.indexKey(), facilityID).Err()
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("redis surveillance: load %s: %w", facilityID, err)
		}
		var picture surveillance.Picture
		if err := json.Unmarshal(body, &picture); err != nil {
			return nil, fmt.Errorf("redis surveillance: corrupt %s picture: %w", facilityID, err)
		}
		if err := picture.Validate(); err != nil {
			return nil, fmt.Errorf("redis surveillance: invalid %s picture: %w", facilityID, err)
		}
		picture.Tracks = picture.SortedTracks()
		pictures = append(pictures, picture)
	}
	sort.Slice(pictures, func(i, j int) bool { return pictures[i].FacilityID < pictures[j].FacilityID })
	return pictures, nil
}
