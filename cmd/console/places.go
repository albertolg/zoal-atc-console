package main

import (
	"context"
	"strings"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// facilityPlaces is where a facility is, for the accent its controllers speak
// with.
//
// An airport answers for itself. A centre is not an airport — Wuhan Center is
// ZHWH — and looking it up as one found nothing, so it was given the American
// default: a Chinese centre speaking with an American voice. ICAO location
// indicators carry their region in their letters (ICAO Doc 7910): ZH is
// central China, as ZHHH Wuhan Tianhe is, and KZAU is the United States as
// KORD is. So a facility that is not an airport is placed by an airport whose
// indicator shares its first two letters, or failing that its first, as the
// dataset publishes it. Answers are kept, because the question is the same
// every time a station speaks.
func facilityPlaces(dataset *navdata.Dataset) transmission.Places {
	var (
		mu    sync.Mutex
		known = map[string]transmission.Place{}
	)
	return func(ctx context.Context, facility string) transmission.Place {
		facility = strings.ToUpper(strings.TrimSpace(facility))
		if dataset == nil || facility == "" {
			return transmission.Place{}
		}
		mu.Lock()
		place, cached := known[facility]
		mu.Unlock()
		if cached {
			return place
		}
		place = placeOf(ctx, dataset, facility)
		mu.Lock()
		known[facility] = place
		mu.Unlock()
		return place
	}
}

func placeOf(ctx context.Context, dataset *navdata.Dataset, facility string) transmission.Place {
	if airport, found, err := dataset.Airport(ctx, facility); err == nil && found {
		return transmission.Place{Country: airport.Country, State: airport.State}
	}
	airports, err := dataset.Airports(ctx)
	if err != nil {
		return transmission.Place{}
	}
	for _, prefix := range []string{prefixOf(facility, 2), prefixOf(facility, 1)} {
		if prefix == "" {
			continue
		}
		for _, summary := range airports {
			icao := strings.ToUpper(summary.ICAO)
			if len(icao) != 4 || !strings.HasPrefix(icao, prefix) {
				continue
			}
			airport, found, err := dataset.Airport(ctx, icao)
			if err != nil || !found || strings.TrimSpace(airport.Country) == "" {
				continue
			}
			// The country, and not the state: a centre's region spans more
			// than the one province or state this airport is in.
			return transmission.Place{Country: airport.Country}
		}
	}
	return transmission.Place{}
}

func prefixOf(facility string, n int) string {
	if len(facility) < 4 || len(facility) < n {
		return ""
	}
	return facility[:n]
}
