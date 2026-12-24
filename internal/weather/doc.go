// Package weather turns observations into the canonical picture a controller
// reads.
//
// Two sources feed one store. X-Plane's weather service publishes the METAR
// file the simulator downloads, and a live console asks for it every fifteen
// minutes (ServiceReader). The shipped client sends its simulator's copy of
// that file on airport change and every ten minutes, and the conditions at the
// aircraft on every telemetry tick (Worker). The store fences on observation
// time, so the newer report of a station stands whichever way it arrived.
package weather
