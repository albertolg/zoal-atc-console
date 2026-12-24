//go:build explore

package exploration_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/x-z7a/zoal-atc-console/test/exploration"
)

// TestDebugPath replays ZOAL_ATC_EXPLORE_PATH (a JSON list of trace labels)
// on the departure console (the arrival with ZOAL_ATC_EXPLORE_ARRIVAL) and prints every position's memory and the menu at
// its end. A tool for reading a dead end, not a check.
func TestDebugPath(t *testing.T) {
	path := os.Getenv("ZOAL_ATC_EXPLORE_PATH")
	if path == "" {
		t.Skip("ZOAL_ATC_EXPLORE_PATH names a path to replay")
	}
	var labels []string
	if err := json.Unmarshal([]byte(path), &labels); err != nil {
		t.Fatal(err)
	}
	console := departureConsole()
	if os.Getenv("ZOAL_ATC_EXPLORE_ARRIVAL") != "" {
		console = arrivalConsole()
	}
	console.Prefix = labels
	console.MaxStates = 1
	printed := false
	console.Goal = func(v exploration.View) bool {
		if !printed {
			printed = true
			body, _ := json.MarshalIndent(map[string]any{"tuned": v.Tuned, "place": v.Place, "flags": v.Flags, "menu": v.Menu, "states": v.States}, "", " ")
			_ = os.WriteFile(os.Getenv("ZOAL_ATC_EXPLORE_OUT"), body, 0o644)
		}
		return true
	}
	if _, err := exploration.Run(t.Context(), console); err != nil {
		t.Fatal(err)
	}
}
