package scenario

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// AssertAct is whether a role read an act as this intent, with these slots.
func AssertAct[I ~string](t testing.TB, act contract.Act[I], intent I, slots map[string]string) {
	t.Helper()
	assert.Equal(t, intent, act.Intent)
	for name, value := range slots {
		assert.Equal(t, value, act.Slot(name), name)
	}
}
