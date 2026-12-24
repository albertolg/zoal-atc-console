package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

// noSettings leaves a test with nothing from the machine it runs on.
func noSettings(t *testing.T) {
	t.Helper()
	for _, variable := range os.Environ() {
		if name, _, _ := strings.Cut(variable, "="); strings.HasPrefix(name, environmentPrefix) {
			t.Setenv(name, "")
		}
	}
	t.Chdir(t.TempDir())
}

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.yaml")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

func TestASettingIsTheFlagThenTheEnvironmentThenTheFileThenTheDefault(t *testing.T) {
	noSettings(t)
	path := writeConfig(t, "addr: 127.0.0.1:1\nprefix: file\nllm_concurrency: 7\ntraffic: false\nllm_timeout: 2m\n")
	t.Setenv("ZOAL_ATC_ADDR", "127.0.0.1:2")
	t.Setenv("ZOAL_ATC_PREFIX", "environment")
	// Compose passes every variable, given or not: blank is not an answer.
	t.Setenv("ZOAL_ATC_LLM_CONCURRENCY", "")

	cfg, err := parseConfig([]string{"-config", path, "-addr", "127.0.0.1:3"})
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:3", cfg.Addr)
	assert.Equal(t, "environment", cfg.RedisPrefix)
	assert.Equal(t, 7, cfg.LLMConcurrent)
	assert.False(t, cfg.Traffic)
	assert.Equal(t, 2*time.Minute, cfg.LLMTimeout)
	assert.Equal(t, 50, cfg.LogMaxMB)
	assert.Equal(t, path, cfg.File)
}

func TestTheFileIsFoundWhereItIsNamedOrWhereTheConsoleRuns(t *testing.T) {
	noSettings(t)
	cfg, err := parseConfig(nil)
	require.NoError(t, err)
	assert.Empty(t, cfg.File, "no file is not an error")

	require.NoError(t, os.WriteFile(configName, []byte("prefix: here"), 0o600))
	cfg, err = parseConfig(nil)
	require.NoError(t, err)
	assert.Equal(t, "here", cfg.RedisPrefix)

	t.Setenv("ZOAL_ATC_CONFIG", writeConfig(t, "prefix: named"))
	cfg, err = parseConfig(nil)
	require.NoError(t, err)
	assert.Equal(t, "named", cfg.RedisPrefix)

	_, err = parseConfig([]string{"-config", "missing.yaml"})
	assert.ErrorContains(t, err, "missing.yaml")
}

// An empty value in the file is a choice, such as no traffic, and not the
// default it would be in the environment.
func TestAnEmptyValueInTheFileIsEmpty(t *testing.T) {
	noSettings(t)
	cfg, err := parseConfig([]string{"-config", writeConfig(t, "timetable: \"\"\nxplane:\n")})
	require.NoError(t, err)
	assert.Empty(t, cfg.Timetable)
	assert.Empty(t, cfg.Xplane)
}

func TestAPathInTheFileStartsAtTheFileOrAtHome(t *testing.T) {
	noSettings(t)
	t.Setenv("HOME", "/Users/anna")
	path := writeConfig(t, "xplane: ~/X-Plane 12\ntimetable: timetable.sqlite\nrecordings: /flights\n")
	cfg, err := parseConfig([]string{"-config", path})
	require.NoError(t, err)
	assert.Equal(t, "/Users/anna/X-Plane 12", cfg.Xplane)
	assert.Equal(t, filepath.Join(filepath.Dir(path), "timetable.sqlite"), cfg.Timetable)
	assert.Equal(t, "/flights", cfg.Recordings)
	assert.Equal(t, "logs/console.jsonl", cfg.LogFile, "a default still starts where the console runs")
}

func TestASettingThatCannotBeReadIsRefusedByName(t *testing.T) {
	noSettings(t)
	for text, want := range map[string]string{
		"xplan: /x":            `unknown setting "xplan"`,
		"traffic: perhaps":     "traffic",
		"log_max_mb:":          "log_max_mb",
		"addr: [a, b]":         "addr takes one value",
		"prefix: a\nprefix: b": "prefix",
	} {
		_, err := parseConfig([]string{"-config", writeConfig(t, text)})
		assert.ErrorContains(t, err, want, "%q", text)
	}
	t.Setenv("ZOAL_ATC_LLM_TIMEOUT", "soon")
	_, err := parseConfig(nil)
	assert.ErrorContains(t, err, "ZOAL_ATC_LLM_TIMEOUT")
}

// The settings the standalone package ships name everything that would
// otherwise be a default meant for a developer's machine, and the ones it
// shows switched off are shown at the value they have.
func TestTheStandaloneSettings(t *testing.T) {
	shipped, err := os.ReadFile(filepath.Join("..", "..", "deploy", "standalone", "config.yaml"))
	require.NoError(t, err)
	noSettings(t)
	parse := func(text string) config {
		t.Helper()
		path := filepath.Join(t.TempDir(), configName)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		cfg, err := parseConfig([]string{"-config", path})
		require.NoError(t, err)
		// Where the file is and what it is called are this test's.
		cfg.Timetable = strings.TrimPrefix(cfg.Timetable, filepath.Dir(path)+"/")
		cfg.LogFile = strings.TrimPrefix(cfg.LogFile, filepath.Dir(path)+"/")
		cfg.TerrainCache = strings.TrimPrefix(cfg.TerrainCache, filepath.Dir(path)+"/")
		cfg.File = ""
		return cfg
	}
	asShipped := parse(string(shipped))
	assert.Equal(t, "127.0.0.1:8765", asShipped.Addr)
	assert.Equal(t, llm.ProviderCodex, asShipped.LLMProvider)
	assert.True(t, asShipped.HasModel())
	assert.Empty(t, asShipped.LLMModel)
	assert.Empty(t, asShipped.RedisAddr)
	assert.Equal(t, "timetable.sqlite", asShipped.Timetable)
	assert.Equal(t, "terrain-cache", asShipped.TerrainCache, "beside everything else it writes")

	off := regexp.MustCompile(`(?m)^#([a-z_]+:)`)
	everything := off.ReplaceAllString(string(shipped), "$1")
	assert.Equal(t, asShipped, parse(everything), "a setting shown switched off is not shown at its default")

	for _, key := range []string{"xplane", "addr", "redis", "timetable", "llm_provider", "llm_url", "recordings", "log_file", "terrain_cache"} {
		assert.Regexp(t, `(?m)^`+key+`:`, string(shipped), "%s is left to a developer's default", key)
	}
}
