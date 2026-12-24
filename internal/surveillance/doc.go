// Package surveillance keeps the world picture: every aircraft's report of
// itself, a real pilot's telemetry and an AI aircraft's trajectory alike,
// filed by area rather than by the simulator's nearest airport.
//
// A report is filed into the two-degree cell the reporter is in and into
// every other cell within 40 NM of it, so the picture of the cell an aircraft
// is in holds every reporter within reach of it. An aircraft that stops
// reporting goes stale before it is dropped, because gone and silent are
// different, and reporter timestamps and picture revisions are fenced in
// Redis so late work from one console cannot replace a newer position.
package surveillance
