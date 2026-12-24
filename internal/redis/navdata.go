package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

const (
	// defaultBuildLease is long enough to parse a world's worth of airports and
	// short enough that a console killed mid-build does not block the next one
	// for long.
	defaultBuildLease = 10 * time.Minute
	// defaultDatasetTTL keeps a dataset well past the point where anything is
	// still reading it, so the previous one is there to roll back to.
	defaultDatasetTTL = 30 * 24 * time.Hour
)

// NavdataStore keeps built datasets where every console can read them.
//
// Chunks and manifests are addressed by dataset ID and never rewritten, so the
// only mutable key here is the active pointer. That is what makes activation
// atomic: a console either sees the old dataset or the new one, never a
// half-built mixture of both.
type NavdataStore struct {
	redis *Client
	lease time.Duration
	ttl   time.Duration
}

func NewNavdataStore(client *Client, lease, ttl time.Duration) *NavdataStore {
	if lease <= 0 {
		lease = defaultBuildLease
	}
	if ttl <= 0 {
		ttl = defaultDatasetTTL
	}
	return &NavdataStore{redis: client, lease: lease, ttl: ttl}
}

func (s *NavdataStore) activeKey() string { return s.redis.Key("navdata", "active") }

func (s *NavdataStore) leaseKey(datasetID string) string {
	return s.redis.Key("navdata", "lease", datasetID)
}

func (s *NavdataStore) manifestKey(datasetID string) string {
	return s.redis.Key("navdata", "manifest", datasetID)
}

// chunkKey hash-tags the dataset so every key one dataset owns lands in the
// same Redis Cluster slot.
func (s *NavdataStore) chunkKey(datasetID string, ref navdata.ChunkRef) string {
	return s.redis.Key("navdata", "chunk", "{"+datasetID+"}", string(ref.Kind), ref.Key)
}

func (s *NavdataStore) Lease(ctx context.Context, datasetID, owner string) (bool, error) {
	held, err := s.redis.Raw().SetNX(ctx, s.leaseKey(datasetID), owner, s.lease).Result()
	if err != nil {
		return false, fmt.Errorf("redis navdata: claim build lease: %w", err)
	}
	return held, nil
}

func (s *NavdataStore) Release(ctx context.Context, datasetID, owner string) error {
	if err := dropIfHolder.Run(ctx, s.redis.Raw(), []string{s.leaseKey(datasetID)}, owner).Err(); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis navdata: release build lease: %w", err)
	}
	return nil
}

func (s *NavdataStore) PutChunk(ctx context.Context, datasetID string, ref navdata.ChunkRef, body []byte) error {
	if err := s.redis.Raw().Set(ctx, s.chunkKey(datasetID, ref), body, s.ttl).Err(); err != nil {
		return fmt.Errorf("redis navdata: store %s chunk %s: %w", ref.Kind, ref.Key, err)
	}
	return nil
}

func (s *NavdataStore) Chunk(ctx context.Context, datasetID string, ref navdata.ChunkRef) ([]byte, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.chunkKey(datasetID, ref)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("redis navdata: load %s chunk %s: %w", ref.Kind, ref.Key, err)
	}
	return body, true, nil
}

func (s *NavdataStore) PutManifest(ctx context.Context, manifest navdata.Manifest) error {
	body, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("redis navdata: encode manifest: %w", err)
	}
	if err := s.redis.Raw().Set(ctx, s.manifestKey(manifest.DatasetID), body, s.ttl).Err(); err != nil {
		return fmt.Errorf("redis navdata: store manifest: %w", err)
	}
	return nil
}

func (s *NavdataStore) Manifest(ctx context.Context, datasetID string) (navdata.Manifest, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.manifestKey(datasetID)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return navdata.Manifest{}, false, nil
	}
	if err != nil {
		return navdata.Manifest{}, false, fmt.Errorf("redis navdata: load manifest: %w", err)
	}
	var manifest navdata.Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return navdata.Manifest{}, false, fmt.Errorf("redis navdata: corrupt manifest: %w", err)
	}
	return manifest, true, nil
}

// swapActive returns the dataset it replaced, so the caller can keep it for a
// rollback window rather than discovering it is gone.
var swapActive = redisgo.NewScript(`
local previous = redis.call('GET', KEYS[1])
redis.call('SET', KEYS[1], ARGV[1])
if previous then return previous end
return ''
`)

// Activate switches the dataset consoles read, and with it which dataset
// expires.
//
// Every chunk is written with the dataset TTL, so a build that is never
// activated, or one that has been replaced, cleans itself up. The active one
// must not: on 17 November the live dataset had 27.8 of its 30 days left and
// nothing would ever refresh them, so a console running a month past its last
// build would have lost its airports mid-flight while the active pointer still
// named them. So the dataset activated is kept with no expiry, and the one it
// replaced is given the TTL again, which is its rollback window. Activating
// the dataset already active is how a console starting up keeps it.
func (s *NavdataStore) Activate(ctx context.Context, datasetID string) (string, error) {
	previous, err := swapActive.Run(ctx, s.redis.Raw(), []string{s.activeKey()}, datasetID).Text()
	if err != nil && !errors.Is(err, redisgo.Nil) {
		return "", fmt.Errorf("redis navdata: activate dataset: %w", err)
	}
	if err := s.expireDataset(ctx, datasetID, 0); err != nil {
		return previous, err
	}
	if previous != "" && previous != datasetID {
		if err := s.expireDataset(ctx, previous, s.ttl); err != nil {
			return previous, err
		}
	}
	return previous, nil
}

// expireDataset sets one expiry on a dataset's manifest and every chunk: none
// at all for zero.
func (s *NavdataStore) expireDataset(ctx context.Context, datasetID string, ttl time.Duration) error {
	apply := func(pipe redisgo.Pipeliner, key string) {
		if ttl <= 0 {
			pipe.Persist(ctx, key)
		} else {
			pipe.Expire(ctx, key, ttl)
		}
	}
	pipe := s.redis.Raw().Pipeline()
	apply(pipe, s.manifestKey(datasetID))
	pattern := s.redis.Key("navdata", "chunk", "{"+datasetID+"}") + ":*"
	var cursor uint64
	for {
		keys, next, err := s.redis.Raw().Scan(ctx, cursor, pattern, 1000).Result()
		if err != nil {
			return fmt.Errorf("redis navdata: list dataset %s: %w", datasetID, err)
		}
		for _, key := range keys {
			apply(pipe, key)
		}
		if pipe.Len() >= 1000 {
			if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
				return fmt.Errorf("redis navdata: expire dataset %s: %w", datasetID, err)
			}
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redisgo.Nil) {
		return fmt.Errorf("redis navdata: expire dataset %s: %w", datasetID, err)
	}
	return nil
}

func (s *NavdataStore) Active(ctx context.Context) (string, bool, error) {
	datasetID, err := s.redis.Raw().Get(ctx, s.activeKey()).Result()
	if errors.Is(err, redisgo.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("redis navdata: read active dataset: %w", err)
	}
	return datasetID, datasetID != "", nil
}
