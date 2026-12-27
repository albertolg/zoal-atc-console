// Package approach is the complete Approach controller vertical slice.
//
// Radar identification, the visual approach, traffic advisories, the handoff to
// Tower, phraseology, readback, timers and private state all live here. The
// package imports no other controller and no infrastructure adapter.
//
// The files every role has (module.go, state.go, pilot.go, judge.go and the
// rest) are described in docs/style.md. pilot.go answers a call and observe.go
// watches the radar, each in the order things are decided; what they decide is
// in a file per subject:
//
//   - The final approach course: final.go (its geometry and the downwind and
//     base beside it), published_final.go (a final that is not down the
//     runway), wind.go (the wind a downwind is flown in), radar.go (distance,
//     bearing and clock position).
//   - Vectors: vectors.go (onto the downwind and the base), turn_on.go (onto
//     final, with the clearance), direct.go (to a fix on the approach),
//     deviation.go (an aircraft not flying them), not_joining.go (one cleared
//     and flying away), three_sixty.go, plan.go,
//     terrain.go (the ground under a heading and a level), terrain_alert.go (an
//     aircraft about to come too close to it).
//   - The arrival: arrival.go (cleared for the approach off it), descent.go
//     (the descent, and the altitude the approach is joined at),
//     past_arrival.go (flown on from the end of it, away from the field),
//     climb_to_join.go (up to it, from below).
//   - The approach: instrument.go (which one, and its clearance), visual.go
//     (the field or the traffic ahead in sight), visual_expected.go,
//     visual_vectors.go (vectored for it), visual_flow.go (seen through to the
//     end), missed.go.
//   - The runway: request.go (one the pilot asks for), runway_change.go (the
//     field turning round), announce.go (telling the frequency).
//   - Sequence and separation: speed.go, final_gap.go (room ahead on the
//     final), opposite_base.go, separation.go, separation_levels.go,
//     level_climb.go (one of two level with each other), traffic_turn.go (one of
//     two turned clear of the other), planned_path.go (where each aircraft will
//     be).
//   - Not landing here: transit.go, transit_arrival.go, transit_climb.go,
//     departures.go.
//   - Other positions: handoff.go (to Tower), handoff_offer.go, coordination.go,
//     inquiry.go (Center on the landline), landed.go (down, and Ground's).
//   - What is said and whether it was heard: altimeter.go, standard.go,
//     stale_decisions.go (decided, and not said in time), reminder.go (the same for
//     "verify readback"), emergency.go.
package approach
