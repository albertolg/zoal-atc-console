package oceanic_test

import "github.com/x-z7a/zoal-atc-console/test/scenario"

// Scenarios in this package prove Oceanic's policy, not a language model's
// reading of English. The shared readback check is a model call like any other,
// so these say what it concluded and let the scenario be about what Oceanic did
// next. Whether the model can actually reach that conclusion from real
// transmissions is a different question, asked by the readback package's own
// tests and by make test-model.

// readbackVerdict is the shared readback check's answer, as a scenario states
// it.
type readbackVerdict = scenario.ReadbackVerdict

// readBackWrongly is a pilot who said an element as something it is not.
func readBackWrongly(element, expected, heard string) readbackVerdict {
	return scenario.ReadBackWrongly(element, expected, heard)
}
