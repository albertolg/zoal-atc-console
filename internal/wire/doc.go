// Package wire is the frame contract between the console and the aircraft that
// connect to it. It is pure: structs, encoding and decoding, no I/O.
//
// The aircraft on the other end is the zoal-atc X-Plane plugin, whose JSON
// parser is hand-written (src/transport/json_util.cpp). Two of its behaviours
// silently corrupt correct JSON, and both are handled here rather than left for
// each call site to remember:
//
//  1. `\uXXXX` escapes are decoded to a literal '?', and any other unrecognised
//     escape fails the whole string parse and drops the field. Go's
//     encoding/json escapes <, > and & as <, > and & by default,
//     so an ATC reply containing an ampersand would reach the pilot as "?".
//     Encode disables that escaping.
//
//  2. Field lookup is a substring search for a bare `"key"` followed by a
//     colon, from the start of the document, first match wins, and it does not
//     respect nesting. So a frame carrying a nested object can have that
//     object's key answer for the envelope's, and every frame here is flat and
//     leads with the discriminating "type". Go emits struct fields in
//     declaration order, which makes the struct layouts in outbound.go the wire
//     order. TestTypeIsFirstKey pins it.
//
//     Free text cannot do this, which was worth finding out from the parser
//     rather than assuming: JSON puts a backslash before every quote inside a
//     value, so a clearance quoting a key at a pilot never produces the bare
//     one the search is looking for. Text still goes last, because it costs
//     nothing and the ordering rule is one rule rather than two.
//
// # What is deliberately missing
//
// There is no navigation data on this wire. The console builds its own dataset
// from sources it can read (docs/design.md, M8). A plugin from before 25 October
// offered apt.dat, CIFP and four more by content hash on every connection; such
// an offer decodes as Unknown and is answered with silence, which is legal on
// this protocol.
package wire
