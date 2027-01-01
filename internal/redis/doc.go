// Package redis owns the console's connection to shared runtime state.
// Packages outside infrastructure receive narrow stores or ports rather than a
// raw client; this package is the one deliberate exception used to build them.
//
// Each store is in the file named for it and implements a port declared by the
// package that uses it. By subject:
//
// Connection: client.go opens one and builds namespaced keys; memory.go is the
// in-process server a console with no Redis address gets; compare_and_set.go
// holds the scripts more than one store needs.
//
// Event streams: streams.go is the durable stream port and every stream's cap;
// pending.go says which consumer holds an earlier input of a flight; prune.go
// forgets the consumers of consoles that have gone.
//
// A flight and its socket: flight.go who is flying, flight_plan.go what was
// filed, trail.go where it has been, ownership.go which console holds the
// socket, generation.go the numbers its acknowledgements carry,
// recording_session.go which recording it belongs to, aircraft_query.go what
// the aircraft was asked.
//
// A pilot's turns: turn_order.go numbers them, sequencer.go releases them in
// that order, conversation.go keeps what was said, model_completion.go keeps
// what the language model answered.
//
// The controllers: controller_state.go their private state,
// controller_timer.go their deadlines, custody.go who has the aircraft and
// where it was last handed, strip.go the clearance the others read, plan.go
// what a position intends, offered_menu.go and menu_fence.go the calls a pilot
// may make by button, guidance_mark.go the taxi lights last published,
// staffing.go which of a field's positions are open.
//
// Shared resources two controllers must not both give away: runway.go,
// runway_decision.go (which runway a field uses), level.go, beacon.go,
// landing_order.go (who is cleared to land),
// stand.go and zone.go.
//
// The radio: airtime.go one transmission at a time on a station's frequency,
// occupancy.go who is talking on a channel, hearing.go who has still to hear
// it, voice.go which voice a station has, transmission_ledger.go what was
// queued and is not yet acknowledged.
//
// The world: surveillance_report.go what each aircraft reported,
// surveillance_picture.go the picture made of it, traffic.go and
// traffic_ledger.go what a cockpit is shown, weather.go, atis.go, navdata.go,
// and ai_aircraft.go the aircraft the console flies itself.
//
// Consoles between themselves: claim.go who said so first, fleet_console.go what
// each holds of the AI fleet, dashboard_throttle.go how often a reader has asked.
//
// A key, a stream name and a JSON field are read by consoles of the last
// build and by recorded flights, so renaming a store never renames its keys.
package redis
