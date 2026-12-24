package recording

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only the last five flights are kept; anything in the directory this worker
// did not make is left where it is.
func TestOnlyTheLastFiveFlightsAreKept(t *testing.T) {
	dir := t.TempDir()
	sessions := []string{
		"2026-10-06-151909-572eb5", "2026-10-14-112222-572eb5", "2026-10-18-113305-f39706",
		"2026-11-02-133839-7a90cf", "2026-11-03-152022-7a90cf", "2026-11-04-162223-7a90cf",
		"2026-11-04-201754-7a90cf",
	}
	for _, name := range sessions {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, name), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name, "telemetry.a.jsonl"), []byte("{}\n"), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "capture.py"), []byte("#"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "fixtures"), 0o755))

	w := &Worker{config: WorkerConfig{Dir: dir, Keep: 5}, log: slog.Default()}
	w.prune(filepath.Join(dir, sessions[len(sessions)-1]))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	sort.Strings(left)
	assert.Equal(t, append(append([]string{}, sessions[2:]...), "capture.py", "fixtures"), left)
}

func TestKeepingNoneMeansKeepingAll(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"2026-10-06-151909-572eb5", "2026-10-14-112222-572eb5"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, name), 0o755))
	}
	(&Worker{config: WorkerConfig{Dir: dir}, log: slog.Default()}).prune("")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 2)
}
