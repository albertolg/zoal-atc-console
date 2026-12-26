// Package center is the complete enroute Center controller vertical slice.
//
// Radar identification, altitude assignment inside its own airspace, traffic
// advisories, the handoff to whoever owns the sky next, phraseology, readback,
// timers and private state all live here. The package imports no other
// controller and no infrastructure adapter.
//
// The files every role has are laid out in docs/style.md: module.go, state.go,
// pilot.go, judge.go, readback.go, observe.go, coordination.go and the rest.
// observe.go and pilot.go are where to start: they hold the order in which
// everything below is asked. The files that are Center's own, by subject:
//
// Whose aircraft it is
//   - airspace.go: who owns the sky at a point, and which owner is this position
//   - handoff.go: who the aircraft goes to next, and the transfer itself
//   - handoff_offer.go: asking the next position first, and answering its asks
//   - handoff_repeat.go: a pilot who was handed on and did not change frequency
//   - handoff_redecided.go: a handoff the aircraft has since flown away from
//   - destination_approach.go: which approach control may take an arrival
//
// Levels
//   - climb.go: the rest of the climb
//   - descent.go: the descent started without being asked
//   - descend_via.go: the descent planned onto a published arrival
//   - altitude_check.go: an aircraft off the level it was given
//   - terrain_alert.go: the alert to one about to come too close to the ground
//   - terrain.go: the ground under a heading, a direct or a descent on either
//
// The route
//   - filed.go: where the flight is going and the route it filed
//   - arrival.go, unfiled_arrival.go: the arrival it is cleared for
//   - runway_change.go: an arrival cleared to a runway no longer in use
//   - direct.go, spelling.go: direct to a fix, and a fix spelled out
//   - deviation.go, resume.go, on_course.go: off the route and back onto it
//   - course.go, radar.go: the geometry of both
//   - plan.go: what this position intends next, drawn on the dashboard
//   - reminder.go: "verify readback", said only while it is still owed
//
// Other traffic and emergencies
//   - separation.go: the minima, safety alerts and owed levels
//   - emergency.go: a mayday or pan-pan, and where it is going to land
//
// Answering questions
//   - answer.go, questions.go, explain.go: the facts this seat holds
//   - lookups.go, landline.go, readings.go, weather.go: what it can find out
//   - open.go, open_tools.go, open_wait.go: the open tier
//     (docs/architecture/lookups.md)
//
// What it says as data is elements.go.
package center
