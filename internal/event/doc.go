// Package event is how independently scalable console components exchange work:
// the versioned envelope a message travels in (envelope.go), the durable stream
// port it travels over (stream.go), the one loop every worker reads a stream
// with (subscription.go), handling different flights side by side where a worker
// asks for it (by_flight.go), how a worker says it is behind (late.go), and the
// clearing out of consumers that have gone (prune.go). It names no transport; the Redis adapter is in internal/redis.
package event
