package redis_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func navdataStore(t *testing.T) *redisstore.NavdataStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewNavdataStore(client, 0, 0)
}

func sampleChunk(t *testing.T) ([]byte, navdata.ChunkRef) {
	t.Helper()
	body, ref, err := navdata.EncodeChunk(navdata.KindAirports, "CYOW",
		map[string]string{"icao": "CYOW"})
	require.NoError(t, err)
	return body, ref
}

// Only one console parses an installation. The rest read what it wrote.
func TestBuildLeaseIsHeldByOneConsole(t *testing.T) {
	store := navdataStore(t)
	held, err := store.Lease(t.Context(), "dataset-a", "console-a")
	require.NoError(t, err)
	assert.True(t, held)

	held, err = store.Lease(t.Context(), "dataset-a", "console-b")
	require.NoError(t, err)
	assert.False(t, held, "a second console must not parse the same dataset")

	// A different dataset is different work and is not blocked by this lease.
	held, err = store.Lease(t.Context(), "dataset-b", "console-b")
	require.NoError(t, err)
	assert.True(t, held)
}

// A build that overran its lease must not delete the lease of whoever took over.
func TestReleasingALeaseSomebodyElseHoldsDoesNothing(t *testing.T) {
	store := navdataStore(t)
	_, err := store.Lease(t.Context(), "dataset-a", "console-a")
	require.NoError(t, err)

	require.NoError(t, store.Release(t.Context(), "dataset-a", "console-b"))
	held, err := store.Lease(t.Context(), "dataset-a", "console-b")
	require.NoError(t, err)
	assert.False(t, held, "console-a still holds this lease")

	require.NoError(t, store.Release(t.Context(), "dataset-a", "console-a"))
	held, err = store.Lease(t.Context(), "dataset-a", "console-b")
	require.NoError(t, err)
	assert.True(t, held)
}

func TestChunksAndManifestsRoundTrip(t *testing.T) {
	store := navdataStore(t)
	body, ref := sampleChunk(t)
	require.NoError(t, store.PutChunk(t.Context(), "dataset-a", ref, body))

	loaded, found, err := store.Chunk(t.Context(), "dataset-a", ref)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, body, loaded)

	var into map[string]string
	require.NoError(t, navdata.DecodeChunk(ref, loaded, &into))
	assert.Equal(t, "CYOW", into["icao"])

	// Chunks are addressed by dataset, so one dataset cannot read another's.
	_, found, err = store.Chunk(t.Context(), "dataset-b", ref)
	require.NoError(t, err)
	assert.False(t, found)

	manifest := navdata.Manifest{DatasetID: "dataset-a", Chunks: []navdata.ChunkRef{ref}}
	require.NoError(t, store.PutManifest(t.Context(), manifest))
	stored, found, err := store.Manifest(t.Context(), "dataset-a")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "dataset-a", stored.DatasetID)
	assert.Len(t, stored.Chunks, 1)
}

// Activation is the single mutable fact in the design: a console sees the old
// dataset or the new one, never a mixture, and the one it replaced stays put.
func TestActivationSwapsAndReportsWhatItReplaced(t *testing.T) {
	store := navdataStore(t)
	_, found, err := store.Active(t.Context())
	require.NoError(t, err)
	assert.False(t, found, "a console with no dataset built must say so")

	previous, err := store.Activate(t.Context(), "dataset-a")
	require.NoError(t, err)
	assert.Empty(t, previous)

	previous, err = store.Activate(t.Context(), "dataset-b")
	require.NoError(t, err)
	assert.Equal(t, "dataset-a", previous, "the replaced dataset is named so it can be rolled back to")

	active, found, err := store.Active(t.Context())
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "dataset-b", active)
}

func TestMissingManifestIsAbsentRatherThanAnError(t *testing.T) {
	store := navdataStore(t)
	_, found, err := store.Manifest(t.Context(), "never-built")
	require.NoError(t, err)
	assert.False(t, found)
}
