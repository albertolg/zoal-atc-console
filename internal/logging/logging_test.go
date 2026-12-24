package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestAGroupedFieldReachesBothSinksUnderItsGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	var stdout bytes.Buffer
	sink, err := open(Config{Path: path}, &stdout)
	require.NoError(t, err)
	sink.Logger.WithGroup("flight").Info("connected", "id", "flight-1")
	require.NoError(t, sink.Close())

	assert.Contains(t, stdout.String(), "flight.id=flight-1")
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var record struct {
		Flight struct {
			ID string `json:"id"`
		} `json:"flight"`
	}
	require.NoError(t, json.Unmarshal(body, &record))
	assert.Equal(t, "flight-1", record.Flight.ID)
}

// A full disk or a closed file must not take the operator's terminal with it.
func TestALogFileThatCannotBeWrittenDoesNotSilenceStdout(t *testing.T) {
	var stdout bytes.Buffer
	sink, err := open(Config{Path: filepath.Join(t.TempDir(), "console.jsonl")}, &stdout)
	require.NoError(t, err)
	require.NoError(t, sink.Close())
	sink.Logger.Info("still here")
	assert.Contains(t, stdout.String(), "still here")
	assert.NoError(t, sink.Close(), "closing twice is not a failure")
}

func TestALogThatCannotBeKeptIsRefusedAtTheStart(t *testing.T) {
	dir := t.TempDir()
	occupied := filepath.Join(dir, "occupied")
	require.NoError(t, os.WriteFile(occupied, nil, 0o600))
	for name, refused := range map[string]struct {
		path     string
		maxBytes int64
		backups  int
		want     string
	}{
		"no path":                     {" ", 10, 1, "path is required"},
		"no room":                     {filepath.Join(dir, "a.jsonl"), 0, 1, "size must be positive"},
		"negative backups":            {filepath.Join(dir, "a.jsonl"), 10, -1, "cannot be negative"},
		"a directory that is a file":  {filepath.Join(occupied, "a.jsonl"), 10, 1, "create log directory"},
		"a log file that is a folder": {dir, 10, 1, "open " + dir},
	} {
		t.Run(name, func(t *testing.T) {
			writer, err := OpenRotatingWriter(refused.path, refused.maxBytes, refused.backups)
			assert.ErrorContains(t, err, refused.want)
			assert.Nil(t, writer)
		})
	}
	_, err := os.Stat(filepath.Join(dir, "a.jsonl"))
	assert.ErrorIs(t, err, os.ErrNotExist, "a refused log leaves no file behind")
}

func TestARestartedConsoleGoesOnWithItsLogAndCountsWhatWasThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	for _, run := range []struct{ write, current string }{
		{"12345", "12345"},
		{"67890", "1234567890"},
		{"A", "A"},
	} {
		writer, err := OpenRotatingWriter(path, 10, 1)
		require.NoError(t, err)
		_, err = writer.Write([]byte(run.write))
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		current, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, run.current, string(current))
	}
	backup, err := os.ReadFile(rotatedPath(path, 1))
	require.NoError(t, err)
	assert.Equal(t, "1234567890", string(backup))
}

func TestAWriterKeepingNoBackupsStartsTheFullFileAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	writer, err := OpenRotatingWriter(path, 10, 0)
	require.NoError(t, err)
	for _, body := range []string{"1234567890", "new"} {
		_, err = writer.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	current, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new", string(current))
	files, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, files, 1)
}

func TestARecordLargerThanTheLimitIsKeptWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	writer, err := OpenRotatingWriter(path, 4, 1)
	require.NoError(t, err)
	written, err := writer.Write([]byte("a long record"))
	require.NoError(t, err)
	assert.Equal(t, 13, written)
	require.NoError(t, writer.Close())
	current, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "a long record", string(current))
	_, err = os.Stat(rotatedPath(path, 1))
	assert.ErrorIs(t, err, os.ErrNotExist, "an empty log is not worth a backup")
}

func TestRecordsWrittenAtOnceStayWholeAcrossARotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	writer, err := OpenRotatingWriter(path, 64, 100)
	require.NoError(t, err)
	want := make([]string, 40)
	var writers sync.WaitGroup
	for index := range want {
		want[index] = fmt.Sprintf("record-%02d", index)
		writers.Go(func() {
			_, err := writer.Write([]byte(want[index] + "\n"))
			assert.NoError(t, err)
		})
	}
	writers.Wait()
	require.NoError(t, writer.Close())

	files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*.jsonl"))
	require.NoError(t, err)
	assert.Greater(t, len(files), 1)
	var kept []string
	for _, file := range files {
		body, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(body), 64)
		kept = append(kept, strings.Fields(string(body))...)
	}
	assert.ElementsMatch(t, want, kept)
}

// A log that cannot be moved aside once is not a console with no log for the
// rest of the day: it goes on in the file it has, and rotates when it can.
func TestARotationThatFailsLosesNoRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.jsonl")
	writer, err := OpenRotatingWriter(path, 10, 1)
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.Close() })
	write := func(body string) {
		written, err := writer.Write([]byte(body))
		require.NoError(t, err)
		assert.Equal(t, len(body), written)
	}
	holds := func(path, want string) {
		body, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, want, string(body))
	}
	// A directory with something in it can be neither removed nor renamed over.
	backup := rotatedPath(path, 1)
	require.NoError(t, os.MkdirAll(filepath.Join(backup, "in the way"), 0o755))

	write("aaaaaaaa")
	write("bbbb")
	write("cccc")
	holds(path, "aaaaaaaabbbbcccc")

	require.NoError(t, os.RemoveAll(backup))
	write("dddd")
	holds(backup, "aaaaaaaabbbbcccc")
	holds(path, "dddd")

	require.NoError(t, writer.Close())
	_, err = writer.Write([]byte("late"))
	assert.Error(t, err, "a closed log is not opened again")
}
