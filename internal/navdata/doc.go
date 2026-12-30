// Package navdata turns an X-Plane installation into the console's own
// versioned dataset.
//
// The console reads the simulator's files directly, from a folder the operator
// controls. Nothing arrives over the aircraft socket: the shipped client offers
// navdata bodies by hash on every connection and the console declines by not
// answering, because it cannot verify a pilot's scenery folder.
//
// # Where things are
//
// Building a dataset:
//   - source.go finds the files, cycle.go reads which cycle they are, and
//     manifest.go fingerprints them into the dataset ID and holds
//     ParserVersion and SchemaVersion.
//   - build.go is the build, step by step; chunk.go encodes what it stores and
//     store.go is the port it stores through.
//
// Airports:
//   - apt.go parses apt.dat, surface.go its taxi graph and hold lines,
//     frequency.go what a published frequency is.
//   - hold_lines.go adds the hold lines the taxi graph leaves out.
//   - renames.go gives a field the cycle renamed its new identifier.
//   - faa_ground.go corrects a US field's Ground frequencies with the FAA's.
//   - spoken.go is the name a position is called by on the radio.
//   - procedures.go reads the published procedures, through internal/cifp.
//
// The Navigraph export, where the installation has one:
//   - navigraph.go (frequencies), navigraph_proc.go, navigraph_ils.go,
//     navigraph_boundary.go and navigraph_declination.go, a table each.
//
// The sky, and who owns it:
//   - atc.go is a Facility and its airspace, from atc.dat; oceanic.go the
//     oceanic areas no file holds.
//   - openair.go parses the published airspace, and terminal_area.go works
//     out which of it is a field's terminal area.
//   - tower.go and tracon.go cut a tower and a TRACON back to their own sky.
//   - channel.go is which of a facility's channels is its own, sector.go a
//     centre's sectors, country.go the state a facility belongs to.
//   - nav.go parses fixes, navaids, airways, holds and safe altitudes.
//
// Reading a dataset:
//   - dataset.go is Dataset: airports, facilities, fixes and safe altitudes.
//   - station.go is the positions it publishes, PublishedStation.
//   - controller.go gives a controller these facts through its own ports, and
//     places.go finds a place by name.
package navdata
