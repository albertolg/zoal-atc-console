package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// configName is the settings file a console reads when it is named none.
const configName = "config.yaml"

// configFile is the settings written in a YAML file: one flat mapping, each
// key an environment variable's name without ZOAL_ATC_, in lower case.
type configFile struct {
	path   string
	values map[string]yaml.Node
}

// findConfigFile is the settings file to read: the one named, and otherwise a
// config.yaml in the working directory or beside the program. Only a file that
// was named has to exist.
func findConfigFile(named string) (string, error) {
	if named != "" {
		if _, err := os.Stat(named); err != nil {
			return "", fmt.Errorf("configuration file: %w", err)
		}
		return filepath.Abs(named)
	}
	candidates := []string{configName}
	if program, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(program); err == nil {
			program = resolved
		}
		candidates = append(candidates, filepath.Join(filepath.Dir(program), configName))
	}
	for _, candidate := range candidates {
		_, err := os.Stat(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("configuration file: %w", err)
		}
		return filepath.Abs(candidate)
	}
	return "", nil
}

// readConfigFile reads the settings at path; no path is no settings. A key
// that is not one of known is refused: a misspelt setting that is silently
// ignored looks exactly like one that was applied.
func readConfigFile(path string, known []string) (configFile, error) {
	if path == "" {
		return configFile{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return configFile{}, fmt.Errorf("configuration file: %w", err)
	}
	file := configFile{path: path}
	if err := yaml.Unmarshal(raw, &file.values); err != nil {
		return configFile{}, fmt.Errorf("%s: %w", path, err)
	}
	var problems []error
	for key, value := range file.values {
		switch {
		case !slices.Contains(known, key):
			problems = append(problems, fmt.Errorf("%s: unknown setting %q", path, key))
		case value.Kind != yaml.ScalarNode:
			problems = append(problems, fmt.Errorf("%s:%d: %s takes one value", path, value.Line, key))
		}
	}
	return file, errors.Join(problems...)
}

// value is what the file gives a setting. One written with nothing after it
// is given the empty value, not its default: it is how a file says "none".
func (f *configFile) value(key string) (string, bool) {
	node, given := f.values[key]
	if !given || node.Tag == "!!null" {
		return "", given
	}
	return strings.TrimSpace(node.Value), true
}

// resolve is a path written in the file: ~ is the home directory, and a
// relative one starts at the file, so a folder holding a console and its
// settings can be moved or started from anywhere.
func (f *configFile) resolve(path string) string {
	if path == "" {
		return ""
	}
	if rest, inHome := strings.CutPrefix(path, "~/"); inHome {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(filepath.Dir(f.path), path)
}
