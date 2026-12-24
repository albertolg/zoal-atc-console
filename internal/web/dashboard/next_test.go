package dashboard

import "testing"

func TestTheNextPointIsTheEndOfTheLegTheAircraftIsNearest(t *testing.T) {
	route := []RoutePoint{
		{Ident: "CYOW", Latitude: 45.0, Longitude: -76.0},
		{Ident: "AAA", Latitude: 45.0, Longitude: -77.0},
		{Ident: "BBB", Latitude: 45.0, Longitude: -78.0},
		{Ident: "CYYZ", Latitude: 44.0, Longitude: -79.0},
	}
	for _, c := range []struct {
		name     string
		lat, lon float64
		want     string
	}{
		{"on the ground at the origin", 45.0, -76.0, "AAA"},
		{"halfway to the first fix", 45.05, -76.5, "AAA"},
		{"just past the first fix", 44.98, -77.1, "BBB"},
		{"vectored north of the second leg", 45.3, -77.6, "BBB"},
		{"on the last leg", 44.5, -78.5, "CYYZ"},
	} {
		if got := nextOnRoute(route, c.lat, c.lon); got < 0 || route[got].Ident != c.want {
			t.Errorf("%s: next is %d, want %s", c.name, got, c.want)
		}
	}
	if got := nextOnRoute(route[:1], 45, -76); got != -1 {
		t.Errorf("one point: next is %d, want -1", got)
	}
}
