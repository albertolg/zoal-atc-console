//go:build xplane

// Two builds of the simulator's own files, compared byte for byte (#1413).
package navdata_test

import (
	"bytes"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The dataset is addressed by what its sources hold, so building them again
// has to store the same chunks.
func TestTwoBuildsOfOneInstallationStoreTheSameBytes(t *testing.T) {
	root := liveInstallation(t)

	first, second := newMemoryStore(), newMemoryStore()
	started := time.Now()
	one := build(t, root, first, "console-a")
	t.Logf("first build took %s", time.Since(started).Round(time.Second))
	two := build(t, root, second, "console-b")
	require.Equal(t, one.Manifest.DatasetID, two.Manifest.DatasetID)
	require.Equal(t, len(first.chunks), len(second.chunks))

	var differing []string
	for key, body := range first.chunks {
		if !bytes.Equal(body, second.chunks[key]) {
			differing = append(differing, key)
		}
	}
	sort.Strings(differing)
	shown := differing
	if len(shown) > 10 {
		shown = shown[:10]
	}
	assert.Empty(t, differing, "%d of %d chunks differ, the first: %v", len(differing), len(first.chunks), shown)
}
