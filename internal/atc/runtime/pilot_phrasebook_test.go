package runtime

import (
	"strconv"
	"strings"
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestPilotMenuVariantsKeepSelectionAndItsValues(t *testing.T) {
	for _, tc := range []struct {
		item  contract.MenuItem
		words []string
	}{
		{contract.MenuItem{Key: "taxi_departure", Sentence: "Ottawa Ground, AC21, request taxi, runway 14"},
			[]string{"Ottawa Ground", "AC21", "runway 14"}},
		{contract.MenuItem{Key: "readback:abc", Readback: true,
			Sentence: "cleared to Toronto as filed, climbing to eight thousand, squawk one two three four, AC21"},
			[]string{"Toronto as filed", "eight thousand", "one two three four", "AC21"}},
	} {
		variants := make(map[string]bool)
		for i := range 20 {
			seed := strconv.Itoa(i)
			item := varyPilotItem(seed, tc.item)
			if item.Key != tc.item.Key || item.Readback != tc.item.Readback {
				t.Fatalf("changed the original selection: %+v", item)
			}
			for _, word := range tc.words {
				if !strings.Contains(item.Sentence, word) {
					t.Errorf("%q lost %q", item.Sentence, word)
				}
			}
			if again := varyPilotItem(seed, tc.item); item.Sentence != again.Sentence {
				t.Errorf("retry changed %q into %q", item.Sentence, again.Sentence)
			}
			variants[item.Sentence] = true
		}
		if len(variants) < 2 {
			t.Errorf("no variation for %q", tc.item.Sentence)
		}
	}
}
