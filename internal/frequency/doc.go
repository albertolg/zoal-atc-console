// Package frequency is a radio channel as something shared: converting one to
// and from the client's MHz (channel.go), where a transmission on it can be
// heard (site.go), who is talking on it and when it goes quiet (occupancy.go),
// who has still to hear what was said (hearing.go) and how busy it has been
// (load.go).
//
// It reports on a channel and decides nothing about who answers it: that is
// internal/routing. The shared records behind its ports are in internal/redis.
package frequency
