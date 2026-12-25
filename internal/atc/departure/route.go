package departure

// A vector SID turns the aircraft toward the first point on its filed route.
// contract.FirstRouteFix finds that point in the route string, telling fixes
// from airways, procedures and airports: in "DCT TUKIR Q806 ILUSI TICAT1" it is
// TUKIR.
