package departure_test

import "github.com/x-z7a/zoal-atc-console/test/scenario"

// Scenarios in this package prove Departure's policy, so they state what the
// shared readback check concluded. Whether the model reaches that conclusion
// from real transmissions is tested by the readback package and make
// test-model.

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
