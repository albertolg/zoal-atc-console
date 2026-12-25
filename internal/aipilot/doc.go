// Package aipilot is the pilot and the cockpit of an aircraft the console flies
// itself. A pilot anywhere else in this console is a person.
//
// An AI aircraft is a flight like any other (docs/architecture/traffic.md, "The
// AI flight"). The rest of the console learns about a real one from a socket:
// the gateway holds its ownership lease, publishes its presence and telemetry,
// reads its egress stream and reports what the aircraft did with each
// transmission. This package does exactly that for an aircraft with no socket,
// on the same streams and under the same lease, so the flight projection,
// surveillance, routing, every controller and the transmission worker work an
// AI flight without knowing it is one.
//
// What it adds is what a socket cannot carry: the elements of each transmission
// it heard (gateway.Egress.Uplink), handed to whoever flies the aircraft. The
// cockpit decides nothing (cockpit.go). What to say is the pilot's (Decide),
// and flying is internal/aipilot/motion's.
package aipilot
