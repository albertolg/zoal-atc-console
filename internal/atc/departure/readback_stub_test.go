package departure_test

import "github.com/x-z7a/zoal-atc-console/test/scenario"

// Scenarios in this package prove Departure's policy, not a language model's
// reading of English. The shared readback check is a model call like any other,
// so these say what it concluded and let the scenario be about what Departure did
// next. Whether the model can actually reach that conclusion from real
// transmissions is a different question, asked by the readback package's own
// tests and by make test-model.

// readbackVerdict is the shared readback check's answer, as a scenario states
// it.
type readbackVerdict = scenario.ReadbackVerdict

// readBackCorrectly is the default. Most scenarios here are about what happens
// after a good readback, so they do not have to say so.
func readBackCorrectly() readbackVerdict { return scenario.ReadBackCorrectly() }

// readBackWrongly is a pilot who said an element as something it is not.
func readBackWrongly(element, expected, heard string) readbackVerdict {
	return scenario.ReadBackWrongly(element, expected, heard)
}
