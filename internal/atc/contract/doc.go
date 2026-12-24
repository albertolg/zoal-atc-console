// Package contract is the boundary between an ATC controller and the runtime
// that executes it: the vocabulary both sides speak, the ports a controller
// reads the world through, and the mechanics every seat does the same way.
//
// Something belongs here when it passes three tests. It holds no role
// vocabulary, so nothing in it knows Tower from Center. It authorizes nothing.
// And it hands back a value or a verdict that the role then acts on. What a
// controller decides, and how it words an instruction, belongs in its own
// package beside this one; Redis, WebSockets, the language model's provider
// and scheduling belong in internal/atc/runtime or outside internal/atc
// altogether.
//
// The files, by subject:
//
// The turn, what a controller is given and what it returns:
//
//   - controller.go: Module, the interface a role implements, and its Definition
//   - role.go: the seven roles
//   - input.go: Input, the fact set of one activation, and its kinds
//   - outcome.go: Outcome, what the role decided: events, a transmission, timers, coordination
//   - recorder.go: Recorder, which assembles one outcome
//   - state_codec.go: a role's private state, written and read back under its schema
//   - uplink.go: the elements of an instruction, as data beside its words
//   - readback_clock.go: the timer that waits for a readback
//   - delivery_recorded.go: what became of a transmission, on the record of the position that said it
//   - record_moved.go: when a record is about another airport or another journey
//   - handoff.go: offering an aircraft to the next position, and its answer
//   - inquiry.go: asking another position a question by landline
//
// What an input carries:
//
//   - flight.go, station.go, aircraft.go: the flight, the position working it, the aircraft's own state
//   - track.go, other_aircraft.go: the other aircraft in the picture, and with the level each was assigned
//   - transcript.go: what the pilot said
//   - frequency.go: a radio channel as a number
//   - exchanges.go: what was said before, across every position
//
// What a role shows besides its replies:
//
//   - menu.go: the calls a pilot can make by button, and the lists of values one opens
//   - plan.go: what the position intends next
//   - guidance.go: the taxi route a cockpit lights
//
// Published facts about a field or the sky:
//
//   - airport.go, surface.go: an airport, its procedures and its taxi diagram
//   - procedure.go, approach.go, fix.go: procedures leg by leg, kinds of approach, fixes
//   - configuration.go: the runway in use, for one aircraft
//   - runway_change.go: the runway a field has turned round to, where this input is the one to announce it
//   - airspace.go, sectors.go: who owns the sky at a point, and which of a split position's sectors
//   - stations.go: the positions a facility publishes
//   - station_field.go: the field a position works, or why it cannot be looked up
//   - weather.go, atis.go: the observation and the broadcast
//   - variation.go: magnetic variation and headings
//   - landing_fields.go: the field an aircraft in an emergency named, or the nearest that can take it
//
// Facts about an aircraft or its operator:
//
//   - flightplan.go, route_fix.go: the plan the pilot filed, and the first point on its route
//   - aircraft_size.go, wake.go: wingspan and wake category by type
//   - telephony.go: an operator's radio name
//   - emergency.go: distress or urgency, and what more was said about it
//
// Resources only one aircraft may hold, and records the roles share:
//
//   - runway.go, zone.go, stand.go: holds on a runway, a stretch of taxiway, a stand
//   - beacon.go: transponder codes
//   - level.go: the level each aircraft was assigned
//   - strip.go: the clearance as issued
//
// Geometry:
//
//   - point.go: where each of these is, as a geo.Point, and where an aircraft will be on its heading; the place itself and the arithmetic between two live in internal/geo
//   - separation.go: whether two aircraft will lose separation, and when
//   - encounter.go: the traffic a level would meet, and what a position report brings near
//   - radar.go: a place as clock position, distance and compass point
//   - terrain.go: the lowest altitude over the ground along a path, and the path a vector is flown
//   - terrain_alert.go: whether an aircraft is about to come too close to the ground
//   - terrain_alerted.go: the alert it was given for that, said once
//
// Asking the language model:
//
//   - model.go: the port and its tasks
//   - absent_model.go: the model of a console started without one
//   - read_model.go: asking again when what the model wrote cannot be read
//   - model_caller.go: whether the call is for an aircraft the console flies
//   - json_objects.go: the JSON objects in what a model wrote, and the span to salvage when none closes
//   - acts.go: a judgement read into the acts of one transmission, by the seat's own intents, ranking and gate
//   - slots.go: the values a model read out of a transmission
//   - turn_observed.go: the record of one transmission as a seat read it
//
// Saying it:
//
//   - spoken.go: digits, frequencies, and how long a sentence takes to say
//   - runway_said.go, thousands_said.go, wind_said.go: a designator, a number and a wind walked, in the words a seat hands in
//   - callsign.go: a callsign as the radio says it
//   - spelling.go: the ICAO spelling alphabet, the word a pilot says for a letter
//   - callsign_heard.go: a callsign as a pilot said it, read back as it is written
//   - frequency_said.go: the channels a transmission names
//   - pilot_station.go, position_name.go: what a pilot, and a controller, calls a position
//   - phrasebook.go: other ways to say a sentence that instructs nothing
//   - standard.go: whose air traffic order the words follow
//   - language.go, messages.go, words.go: the pilot's language, a role's sentences in it, and text carried in both
//
// Switches:
//
//   - settings.go: what an operator turned on
package contract
