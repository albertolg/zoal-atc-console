package departure

// The first point on the aircraft's own route, read off the clearance.
//
// A filed route is a string and reaches a controller as one, deliberately:
// "cleared as filed" exists precisely so that neither controller nor pilot has
// to say a route both of them already have. But a vector SID is an instruction
// to be turned toward the first point on it, so this position has to know which
// token that is — not the whole route, not where any of it goes, just the first
// place the aeroplane is trying to reach.
//
// Everything here is about telling three kinds of token apart in a string that
// names all three: DCT TUKIR Q806 ILUSI TICAT1.
