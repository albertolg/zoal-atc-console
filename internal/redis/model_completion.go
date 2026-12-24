package redis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	redisgo "github.com/redis/go-redis/v9"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const defaultModelCompletionTTL = 24 * time.Hour

// ModelCompletionStore shares canonical model results across stateless console
// processes. The caller's fingerprint includes input, role, task and prompt.
type ModelCompletionStore struct {
	redis *Client
	ttl   time.Duration
}

func NewModelCompletionStore(client *Client, ttl time.Duration) *ModelCompletionStore {
	if ttl <= 0 {
		ttl = defaultModelCompletionTTL
	}
	return &ModelCompletionStore{redis: client, ttl: ttl}
}

func (s *ModelCompletionStore) key(fingerprint string) string {
	sum := sha256.Sum256([]byte(fingerprint))
	return s.redis.Key("model", "completion", hex.EncodeToString(sum[:]))
}

func (s *ModelCompletionStore) Load(ctx context.Context, fingerprint string) (contract.ModelResponse, bool, error) {
	body, err := s.redis.Raw().Get(ctx, s.key(fingerprint)).Bytes()
	if errors.Is(err, redisgo.Nil) {
		return contract.ModelResponse{}, false, nil
	}
	if err != nil {
		return contract.ModelResponse{}, false, fmt.Errorf("redis model: load completion: %w", err)
	}
	var completion contract.ModelResponse
	if err := json.Unmarshal(body, &completion); err != nil {
		return contract.ModelResponse{}, false, fmt.Errorf("redis model: corrupt completion: %w", err)
	}
	if err := completion.Validate(); err != nil {
		return contract.ModelResponse{}, false, fmt.Errorf("redis model: invalid completion: %w", err)
	}
	return completion, true, nil
}

func (s *ModelCompletionStore) SaveIfAbsent(ctx context.Context, fingerprint string, completion contract.ModelResponse) (contract.ModelResponse, error) {
	if err := completion.Validate(); err != nil {
		return contract.ModelResponse{}, err
	}
	// Raw is provider HTTP evidence for the process-local DEBUG log, not state
	// required to replay policy. Keep the canonical parsed response in Redis
	// without duplicating a potentially large raw body across the fleet.
	storedCompletion := completion
	storedCompletion.Raw = ""
	body, err := json.Marshal(storedCompletion)
	if err != nil {
		return contract.ModelResponse{}, fmt.Errorf("redis model: encode completion: %w", err)
	}
	stored, err := s.redis.Raw().SetNX(ctx, s.key(fingerprint), body, s.ttl).Result()
	if err != nil {
		return contract.ModelResponse{}, fmt.Errorf("redis model: save completion: %w", err)
	}
	if stored {
		return completion, nil
	}
	canonical, found, err := s.Load(ctx, fingerprint)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	if !found {
		return contract.ModelResponse{}, fmt.Errorf("redis model: completion disappeared during arbitration")
	}
	return canonical, nil
}
