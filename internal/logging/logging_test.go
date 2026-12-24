package logging

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSinkWritesInfoToStdoutAndDebugToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "console.jsonl")
	var stdout bytes.Buffer
	sink, err := open(Config{Path: path, MaxBytes: 1 << 20, MaxBackups: 2}, &stdout)
	require.NoError(t, err)

	logger := sink.Logger.With("instance", "console-a")
	logger.Debug("report ignored", "event_id", "event-1")
	logger.Info("aircraft connected", "flight_id", "flight-1")
	require.NoError(t, sink.Close())

	assert.Contains(t, stdout.String(), "aircraft connected")
	assert.NotContains(t, stdout.String(), "report ignored")

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	require.Len(t, lines, 2)
	for _, line := range lines {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		assert.Equal(t, "console-a", record["instance"])
	}
	assert.Contains(t, string(body), "report ignored")
	assert.Contains(t, string(body), "aircraft connected")
}

func TestRotatingWriterBoundsBackups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	writer, err := OpenRotatingWriter(path, 10, 2)
	require.NoError(t, err)

	_, err = writer.Write([]byte("1234567890"))
	require.NoError(t, err)
	_, err = writer.Write([]byte("A"))
	require.NoError(t, err)
	_, err = writer.Write([]byte("BCDEFGHIJK"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	current, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "BCDEFGHIJK", string(current))
	backupOne, err := os.ReadFile(rotatedPath(path, 1))
	require.NoError(t, err)
	assert.Equal(t, "A", string(backupOne))
	backupTwo, err := os.ReadFile(rotatedPath(path, 2))
	require.NoError(t, err)
	assert.Equal(t, "1234567890", string(backupTwo))
	_, err = os.Stat(rotatedPath(path, 3))
	assert.ErrorIs(t, err, os.ErrNotExist)
}
