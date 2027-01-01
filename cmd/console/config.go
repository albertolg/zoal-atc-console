package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/fleet"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// config is the console's settings.
type config struct {
	// File is the configuration file they were read from, empty for none.
	File             string
	Addr             string
	RedisAddr        string
	RedisPrefix      string
	Xplane           string
	Scenery          string
	TerrainCache     string
	LLMProvider      string
	LLMURL           string
	LLMModel         string
	LLMTimeout       time.Duration
	LLMQuick         time.Duration
	LLMConcurrent    int
	FlightPlans      bool
	WeatherService   bool
	OpenLookups      bool
	PilotsHearPilots bool
	Traffic          bool
	BuildNavdata     bool
	Instance         string
	Token            string
	DashboardToken   string
	LogFile          string
	Recordings       string
	Timetable        string
	TimetableAt      string
	FleetCeiling     int
	FleetByGroup     bool
	RecordingsKeep   int
	LogMaxMB         int
	LogBackups       int
}

// environmentPrefix starts every variable the console reads. The rest of the
// name, in lower case, is the setting's key in the configuration file.
const environmentPrefix = "ZOAL_ATC_"

// setting is one flag's other name, and whether it holds a path, which a
// configuration file may write from its own directory or from home.
type setting struct {
	env  string
	path bool
}

func (s *setting) key() string {
	return strings.ToLower(strings.TrimPrefix(s.env, environmentPrefix))
}

// parseConfig reads the console's settings. Each is the first of these that
// gives it: its flag, its environment variable, the configuration file, and
// the default written here. A variable that is set and blank gives nothing,
// because compose passes every variable whether or not it was given one.
func parseConfig(arguments []string) (config, error) {
	var cfg config
	flags := flag.NewFlagSet("console", flag.ExitOnError)
	settings := make(map[string]setting)
	// add names a flag's environment variable, beside the flag it belongs to.
	add := func(name, env string) { settings[name] = setting{env: environmentPrefix + env} }
	addPath := func(name, env string) { settings[name] = setting{env: environmentPrefix + env, path: true} }

	flags.StringVar(&cfg.Addr, "addr", ":8765", "address to listen on for aircraft and the operator UI")
	add("addr", "ADDR")
	flags.BoolVar(&cfg.FlightPlans, "flight-plans", true,
		"fetch a pilot's filed plan from SimBrief when their panel asks")
	add("flight-plans", "FLIGHT_PLANS")
	flags.BoolVar(&cfg.WeatherService, "weather-service", true,
		"read METARs from X-Plane's weather service every five minutes, beside the file each connected simulator sends")
	add("weather-service", "WEATHER_SERVICE")
	flags.BoolVar(&cfg.OpenLookups, "open-lookups", true,
		"the open tier of answering, where the model's checked sentence is spoken")
	add("open-lookups", "OPEN_LOOKUPS")
	flags.BoolVar(&cfg.PilotsHearPilots, "pilots-hear-pilots", true,
		"speak a real pilot's call to the other real pilots tuned to its frequency")
	add("pilots-hear-pilots", "PILOTS_HEAR_PILOTS")
	flags.BoolVar(&cfg.Traffic, "traffic", true,
		"serve traffic_v1 clients the other pilots and the AI aircraft near them")
	add("traffic", "TRAFFIC")
	flags.BoolVar(&cfg.BuildNavdata, "build-navdata", false,
		"build and activate the navdata dataset, then exit without serving; a rollout runs this first so no replica builds it inside its health check")
	add("build-navdata", "BUILD_NAVDATA")
	flags.StringVar(&cfg.RedisAddr, "redis", "", "shared Redis address; empty runs Redis inside this process, which keeps nothing across a restart and shares nothing with another console")
	add("redis", "REDIS")
	flags.StringVar(&cfg.RedisPrefix, "prefix", "atc", "Redis key prefix")
	add("prefix", "PREFIX")
	flags.StringVar(&cfg.Xplane, "xplane", "~/X-Plane 12", "X-Plane installation to build the navdata dataset from")
	addPath("xplane", "XPLANE")
	flags.StringVar(&cfg.Scenery, "scenery", "", "global scenery folder the ground's height is read from, the one holding \"Earth nav data\"; empty is the one in the X-Plane installation")
	addPath("scenery", "SCENERY")
	flags.StringVar(&cfg.TerrainCache, "terrain-cache", terrain.DefaultCache(), "folder the ground's height is kept in once read from the scenery, 60 KB a degree square; empty reads the scenery again after every restart")
	addPath("terrain-cache", "TERRAIN_CACHE")
	flags.StringVar(&cfg.LLMProvider, "llm-provider", llm.ProviderOllama, "what controller language judgement asks: ollama, or the codex or copilot CLI installed and logged in on this machine")
	add("llm-provider", "LLM_PROVIDER")
	flags.StringVar(&cfg.LLMURL, "llm-url", "http://192.168.68.54:11434", "Ollama base URL, unused by the CLIs; none runs with no model whatever the provider, taking calls by button")
	add("llm-url", "LLM_URL")
	flags.StringVar(&cfg.LLMModel, "llm-model", "", "model required by controller workers; empty is "+llm.DefaultOllamaModel+" on Ollama and the CLI's own default on a CLI")
	add("llm-model", "LLM_MODEL")
	flags.DurationVar(&cfg.LLMTimeout, "llm-timeout", 6*time.Minute, "maximum duration of model warm-up or one answer a controller reasons about")
	add("llm-timeout", "LLM_TIMEOUT")
	flags.DurationVar(&cfg.LLMQuick, "llm-judge-timeout", llm.DefaultQuickTimeout, "maximum duration of one intent judgement, readback check or sector reading")
	add("llm-judge-timeout", "LLM_JUDGE_TIMEOUT")
	flags.IntVar(&cfg.LLMConcurrent, "llm-concurrency", 2,
		"controller model calls allowed to reach the provider at once")
	add("llm-concurrency", "LLM_CONCURRENCY")
	flags.StringVar(&cfg.Instance, "instance", defaultInstanceID(), "unique consumer instance name")
	add("instance", "INSTANCE")
	flags.StringVar(&cfg.Token, "token", "", "bearer token required on the aircraft upgrade; empty leaves the endpoint open")
	add("token", "PLUGIN_TOKEN")
	flags.StringVar(&cfg.DashboardToken, "dashboard-token", "",
		"credential required to read the dashboard; empty leaves it open, with a warning")
	add("dashboard-token", "DASHBOARD_TOKEN")
	flags.StringVar(&cfg.Recordings, "recordings", "",
		"directory to record every flight session into, for replay; empty records nothing")
	addPath("recordings", "RECORDINGS")
	flags.StringVar(&cfg.Timetable, "timetable", timetable.DefaultPath(),
		"the real day's airline traffic; defaults to timetable.sqlite beside the executable; "+
			"empty or missing means no traffic")
	addPath("timetable", "TIMETABLE")
	flags.StringVar(&cfg.TimetableAt, "timetable-at", "",
		"HH:MM, UTC: fly the timetable from this time of day, whenever the console starts, so load runs are "+
			"comparable; empty flies the wall clock's hour")
	add("timetable-at", "TIMETABLE_AT")
	flags.IntVar(&cfg.FleetCeiling, "fleet-ceiling", fleet.DefaultCeiling,
		"the most AI aircraft this console flies at once; each pilot, or pilots at one field, get up to 50")
	add("fleet-ceiling", "FLEET_CEILING")
	flags.BoolVar(&cfg.FleetByGroup, "fleet-by-group", true,
		"share the AI aircraft out between the consoles, each flying what is around some of the pilots; "+
			"false has one console fly them all")
	add("fleet-by-group", "FLEET_BY_GROUP")
	flags.IntVar(&cfg.RecordingsKeep, "recordings-keep", 5,
		"flight recordings to keep; the oldest beyond this many are removed when a new one begins (0 keeps all)")
	add("recordings-keep", "RECORDINGS_KEEP")
	flags.StringVar(&cfg.LogFile, "log-file", "logs/console.jsonl",
		"rotating structured log file; {instance} is replaced by the instance name")
	addPath("log-file", "LOG_FILE")
	flags.IntVar(&cfg.LogMaxMB, "log-max-mb", 50, "rotate the log after this many MiB")
	add("log-max-mb", "LOG_MAX_MB")
	flags.IntVar(&cfg.LogBackups, "log-backups", 5, "number of rotated log files to retain")
	add("log-backups", "LOG_BACKUPS")
	flags.StringVar(&cfg.File, "config", "",
		"YAML file of settings; empty reads config.yaml from the working directory or beside the program, where there is one")
	add("config", "CONFIG")
	flags.VisitAll(func(f *flag.Flag) { f.Usage += " [" + settings[f.Name].env + "]" })

	if err := flags.Parse(arguments); err != nil {
		return config{}, err
	}
	if cfg.File == "" {
		cfg.File = strings.TrimSpace(os.Getenv(settings["config"].env))
	}
	var err error
	if cfg.File, err = findConfigFile(cfg.File); err != nil {
		return config{}, err
	}
	var keys []string
	for name, setting := range settings {
		if name != "config" {
			keys = append(keys, setting.key())
		}
	}
	file, err := readConfigFile(cfg.File, keys)
	if err != nil {
		return config{}, err
	}
	typed := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { typed[f.Name] = true })
	var problems []error
	flags.VisitAll(func(f *flag.Flag) {
		if typed[f.Name] || f.Name == "config" {
			return
		}
		setting := settings[f.Name]
		value, from := strings.TrimSpace(os.Getenv(setting.env)), setting.env
		if value == "" {
			written, given := file.value(setting.key())
			if !given {
				return
			}
			if setting.path {
				written = file.resolve(written)
			}
			value, from = written, file.path+": "+setting.key()
		}
		if err := flags.Set(f.Name, value); err != nil {
			problems = append(problems, fmt.Errorf("%s: %q: %w", from, value, err))
		}
	})
	if err := errors.Join(problems...); err != nil {
		return config{}, err
	}
	cfg.LLMProvider = strings.ToLower(strings.TrimSpace(cfg.LLMProvider))
	if cfg.LLMModel == "" && cfg.LLMProvider == llm.ProviderOllama {
		cfg.LLMModel = llm.DefaultOllamaModel
	}

	// Colocated instances write distinct files. In a container the log
	// directory is a host folder shared by every replica, so the name has to
	// carry the instance: one shared path would interleave two consoles' logs,
	// and a log inside the container went with it the moment `compose --watch`
	// replaced it — which is how the one that would have said why a console
	// stopped transmitting was lost.
	cfg.LogFile = strings.ReplaceAll(cfg.LogFile, "{instance}", cfg.Instance)
	return cfg, nil
}

// JudgeTimeout is the bound on model warm-up and on the one answer a
// controller is allowed to reason about.
func (cfg *config) JudgeTimeout() time.Duration {
	if cfg.LLMTimeout <= 0 {
		return 3 * time.Minute
	}
	return cfg.LLMTimeout
}

func defaultInstanceID() string {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "console"
	}
	if short, _, ok := strings.Cut(hostname, "."); ok {
		hostname = short
	}
	return fmt.Sprintf("%s-%d", hostname, os.Getpid())
}

// HasModel reports whether a language model was configured. "none", or no URL
// for a provider that needs one, is a console that takes calls by button.
func (cfg *config) HasModel() bool {
	url := strings.TrimSpace(cfg.LLMURL)
	if url == "" {
		return cfg.LLMProvider != llm.ProviderOllama
	}
	return !strings.EqualFold(url, "none")
}

// Backend is the provider the controllers' model is asked of.
func (cfg *config) Backend() llm.BackendConfig {
	return llm.BackendConfig{Provider: cfg.LLMProvider, URL: cfg.LLMURL, Model: cfg.LLMModel}
}
