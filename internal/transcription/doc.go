// Package transcription keeps every cockpit supplied with the prompt it
// transcribes its pilot's turns with: the callsign and how it is said, the
// station on the channel, the field's positions, runways and places, and the
// filed route.
//
// Nothing here transcribes. The plugin does that in the cockpit, and sends
// the words (internal/turn).
package transcription
