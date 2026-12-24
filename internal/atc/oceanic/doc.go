// Package oceanic is the complete Oceanic controller vertical slice.
//
// Position reports, altitude verification, level assignment inside its own
// area, the handoff at the edge of it, phraseology, readback, timers and
// private state all live here. The package imports no other controller and no
// infrastructure adapter.
//
// It is the one position in this console with no radar. Everything a terminal
// or enroute controller does by looking at a target, this does by listening to
// the aircraft tell it where the aircraft is — and the console can check that
// against what the simulator reports, which is the one advantage a real oceanic
// controller does not have.
package oceanic
