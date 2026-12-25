// Package oceanic is the complete Oceanic controller vertical slice.
//
// Position reports, altitude verification, level assignment inside its own
// area, the handoff at the edge of it, phraseology, readback, timers and
// private state all live here. The package imports no other controller and no
// infrastructure adapter.
//
// It is the one position in this console with no radar. It works from what the
// aircraft reports, and checks that against the position and altitude the
// simulator reports.
package oceanic
