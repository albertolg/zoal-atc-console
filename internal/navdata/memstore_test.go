package navdata_test

import (
	"context"
	"fmt"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// memoryStore is the in-process dataset store the deterministic tests use.
type memoryStore struct {
	mutex     sync.Mutex
	leases    map[string]string
	chunks    map[string][]byte
	manifests map[string]navdata.Manifest
	active    string
	Bytes     int
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		leases: map[string]string{}, chunks: map[string][]byte{},
		manifests: map[string]navdata.Manifest{},
	}
}

func (s *memoryStore) Lease(_ context.Context, datasetID, owner string) (bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if held, taken := s.leases[datasetID]; taken && held != owner {
		return false, nil
	}
	s.leases[datasetID] = owner
	return true, nil
}

func (s *memoryStore) Release(_ context.Context, datasetID, owner string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.leases[datasetID] == owner {
		delete(s.leases, datasetID)
	}
	return nil
}

func (s *memoryStore) key(datasetID string, ref navdata.ChunkRef) string {
	return fmt.Sprintf("%s/%s/%s", datasetID, ref.Kind, ref.Key)
}

func (s *memoryStore) PutChunk(_ context.Context, datasetID string, ref navdata.ChunkRef, body []byte) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.chunks[s.key(datasetID, ref)] = body
	s.Bytes += len(body)
	return nil
}

func (s *memoryStore) Chunk(_ context.Context, datasetID string, ref navdata.ChunkRef) ([]byte, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	body, found := s.chunks[s.key(datasetID, ref)]
	return body, found, nil
}

func (s *memoryStore) PutManifest(_ context.Context, manifest navdata.Manifest) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.manifests[manifest.DatasetID] = manifest
	return nil
}

func (s *memoryStore) Manifest(_ context.Context, datasetID string) (navdata.Manifest, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	manifest, found := s.manifests[datasetID]
	return manifest, found, nil
}

func (s *memoryStore) Activate(_ context.Context, datasetID string) (string, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	previous := s.active
	s.active = datasetID
	return previous, nil
}

func (s *memoryStore) Active(context.Context) (string, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.active, s.active != "", nil
}
