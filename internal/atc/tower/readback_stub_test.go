package tower_test

import "github.com/x-z7a/zoal-atc-console/test/scenario"

// Scenarios in this package test Tower's policy, not a language model's reading
// of English, so they state what the shared readback check concluded. Whether
// the model reaches that conclusion from real transmissions is tested by the
// readback package and by make test-model.

// readbackVerdict is the shared readback check's answer, as a scenario states
// it.
type readbackVerdict = scenario.ReadbackVerdict

// readBackWrongly is a pilot who said an element as something it is not.
func readBackWrongly(element, expected, heard string) readbackVerdict {
	return scenario.ReadBackWrongly(element, expected, heard)
}
