// Package wire is the frame contract between the console and the aircraft that
// connect to it. It is pure: structs, encoding and decoding, no I/O.
//
// The aircraft on the other end is the zoal-atc X-Plane plugin, whose JSON
// parser is hand-written (src/transport/json_util.cpp). Two of its behaviours
// silently corrupt correct JSON, and both are handled here:
//
//  1. `\uXXXX` escapes are decoded to a literal '?', and any other unrecognised
//     escape fails the whole string parse and drops the field. Go's
//     encoding/json escapes <, > and & as \u003c, \u003e and \u0026 by default,
//     so an ATC reply containing an ampersand would reach the pilot as "?".
//     Encode disables that escaping.
//
//  2. Field lookup is a substring search for a bare `"key"` followed by a
//     colon, from the start of the document, first match wins, and it does not
//     respect nesting. A nested object's key can therefore answer for the
//     envelope's, so frames are flat and lead with the discriminating "type".
//     The GUI, traffic and taxi_route frames may nest, for the reasons beside
//     them. Go emits struct fields in declaration order, which makes the struct
//     layouts in outbound.go the wire order. TestTypeIsFirstKey pins it.
//
//     Free text cannot shadow a key: JSON puts a backslash before every quote
//     inside a value, so it never produces the bare key the search looks for.
//     Text still goes last, to keep one ordering rule.
//
// # What is deliberately missing
//
// There is no navigation data on this wire. The console builds its own dataset
// from sources it can read (docs/design.md, M8). An older plugin may offer
// apt.dat, CIFP and other files by content hash on connecting; such an offer
// decodes as Unknown and is not answered, which this protocol allows.
package wire
