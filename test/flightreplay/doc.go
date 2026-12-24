// Package flightreplay flies a captured flight through a console again.
//
// One real journey was recorded off the Redis it ran on — presence, telemetry,
// weather, every transcript with the radio fact stamped at push-to-talk, and
// the aircraft's acknowledgements. This puts those back in, in order, against a
// console assembled the way `cmd/console` assembles one, and collects what the
// controllers say.
//
// It drives transcripts rather than audio. That is the seam worth having: the
// words are real and carry the damage this console's own transcriber did to
// them, and nothing has to keep a whole flight of PCM alive to exercise
// routing, seven controllers, coordination and delivery. Transcription has its
// own tests, against real synthesised speech.
//
// What comes out is a transcript of what a pilot would hear today, which is not
// what they heard on the day. A capture's own record of the day is kept as
// evidence rather than as an expectation.
package flightreplay
