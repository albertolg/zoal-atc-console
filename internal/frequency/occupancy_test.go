package frequency_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

// An aircraft is excused the quiet kept for its own readback and nobody
// else's; an instruction is excused every station's place in the queue.
func TestOnlyTheHoldersNamedAreExcepted(t *testing.T) {
	jazz := frequency.ReadbackHolder("JZA450")
	for name, test := range map[string]struct {
		holder string
		except []string
		want   bool
	}{
		"nobody is":                         {jazz, nil, false},
		"its own readback":                  {jazz, []string{frequency.PilotHolder("JZA450"), jazz}, true},
		"another's whose name begins alike": {frequency.ReadbackHolder("JZA4501"), []string{jazz}, false},
		"its call is not its readback":      {frequency.PilotHolder("JZA450"), []string{jazz}, false},
		"any station's next up":             {frequency.NextUpHolder("CYOW_GND"), []string{frequency.AnyNextUp}, true},
		"one station's next up":             {frequency.NextUpHolder("CYOW_GND"), []string{frequency.NextUpHolder("CYOW_GND")}, true},
		"another station's next up":         {frequency.NextUpHolder("CYUL_GND"), []string{frequency.NextUpHolder("CYOW_GND")}, false},
		"a controller already talking":      {frequency.ControllerHolder("CYOW_GND"), []string{frequency.AnyNextUp}, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, frequency.Excepted(test.holder, test.except))
		})
	}
}
