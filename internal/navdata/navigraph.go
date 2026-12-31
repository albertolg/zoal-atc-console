package navdata

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver; pure Go, no C toolchain

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// KindAirportFrequencies is the Navigraph (Jeppesen) airport communications
// table Little Navmap exports: every field's published ground, tower, clearance
// and terminal frequencies. X-Plane's own apt.dat often lacks some of them,
// which would leave a controller telling a pilot to contact a position with no
// frequency to tune.
const KindAirportFrequencies Kind = "airport_frequencies"

// navigraphDatabase is where the operator keeps the export, under the X-Plane
// installation's Custom Data like every other cycle file.
var navigraphDatabase = []string{"Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite"}

// navigraphServices are the communication types that are a controller position
// at a field. Everything else in the table (ATIS, UNICOM, ramp, flight service,
// weather broadcasts, a centre listed at the airport) is either not a
// controller or comes from the enroute files.
var navigraphServices = map[string]Service{
	"G":   ServiceGround,
	"T":   ServiceTower,
	"C":   ServiceDelivery,
	"A":   ServiceApproach,
	"ARR": ServiceApproach,
	"D":   ServiceDeparture,
}

// navigraphOrder is the order a field's added services are listed in, so two
// builds of the same files store the same bytes.
var navigraphOrder = []Service{ServiceDelivery, ServiceGround, ServiceTower, ServiceDeparture, ServiceApproach}

// navigraphSuffix is the position word added to the published facility name,
// so the name says the role the way apt.dat names do: "NOI BAI GND".
var navigraphSuffix = map[Service]string{
	ServiceGround:    "GND",
	ServiceTower:     "TWR",
	ServiceDelivery:  "DEL",
	ServiceApproach:  "APP",
	ServiceDeparture: "DEP",
}

// SupplementFrequencies adds, to every airport already parsed, the controller
// services Navigraph publishes and its apt.dat does not, and returns how many
// frequencies were added.
//
// Only services the airport lacks entirely are added. A field that publishes
// Ground keeps its own Ground positions, because they may be named sectors that
// a list of numbers would flatten.
func SupplementFrequencies(ctx context.Context, path string, airports map[string]*Airport) (int, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return 0, fmt.Errorf("navdata: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(a.ident, ''), COALESCE(c.type, ''), COALESCE(c.frequency, 0), COALESCE(c.name, '')
		FROM com c JOIN airport a ON a.airport_id = c.airport_id
		ORDER BY a.ident, c.com_id`)
	if err != nil {
		return 0, fmt.Errorf("navdata: read %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()

	published := map[string]map[Service][]Frequency{}
	for rows.Next() {
		var ident, kind, name string
		var khz int64
		if err := rows.Scan(&ident, &kind, &khz, &name); err != nil {
			return 0, fmt.Errorf("navdata: read %s: %w", path, err)
		}
		service, controlled := navigraphServices[strings.ToUpper(strings.TrimSpace(kind))]
		hz := navigraphHz(khz)
		if !controlled || hz == 0 {
			continue
		}
		ident = strings.ToUpper(strings.TrimSpace(ident))
		if airports[ident] == nil {
			continue
		}
		if published[ident] == nil {
			published[ident] = map[Service][]Frequency{}
		}
		label := strings.TrimSpace(name)
		if label == "" {
			label = ident
		}
		published[ident][service] = append(published[ident][service], Frequency{
			Service: service, Hz: hz, Name: label + " " + navigraphSuffix[service],
			Code: "navigraph:" + strings.ToUpper(kind),
		})
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("navdata: read %s: %w", path, err)
	}

	added := 0
	for ident, services := range published {
		airport := airports[ident]
		has := map[Service]bool{}
		for _, frequency := range airport.Frequencies {
			has[frequency.Service] = true
		}
		for _, service := range navigraphOrder {
			if has[service] {
				continue
			}
			seen := map[contract.FrequencyHz]bool{}
			for _, frequency := range services[service] {
				if seen[frequency.Hz] {
					continue
				}
				seen[frequency.Hz] = true
				airport.Frequencies = append(airport.Frequencies, frequency)
				added++
			}
		}
	}
	return added, nil
}

// ReadCentreChannels is the centre frequency each airport in the export lists
// as the one to call near it (`com` type CTR), by airport identifier: the
// field's low-altitude sector, which PlaceSectors makes a position.
func ReadCentreChannels(ctx context.Context, path string) (map[string][]contract.FrequencyHz, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, fmt.Errorf("navdata: open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(a.ident, ''), COALESCE(c.frequency, 0)
		FROM com c JOIN airport a ON a.airport_id = c.airport_id
		WHERE c.type = 'CTR'
		ORDER BY a.ident, c.com_id`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	published := map[string][]contract.FrequencyHz{}
	for rows.Next() {
		var ident string
		var khz int64
		if err := rows.Scan(&ident, &khz); err != nil {
			return nil, fmt.Errorf("navdata: read %s: %w", path, err)
		}
		ident = strings.ToUpper(strings.TrimSpace(ident))
		if hz := navigraphHz(khz); hz != 0 && ident != "" {
			published[ident] = append(published[ident], hz)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("navdata: read %s: %w", path, err)
	}
	return published, nil
}

// navigraphHz converts a frequency the table stores in whole kilohertz to the
// channel a pilot tunes. The export drops the last digit of a 25 kHz channel,
// so 126.575 is stored as 126570: a value ending 20 or 70 is .x25 or .x75.
func navigraphHz(khz int64) contract.FrequencyHz {
	if khz < 108000 || khz > 137000 {
		return 0
	}
	if rest := khz % 100; rest == 20 || rest == 70 {
		khz += 5
	}
	return contract.FrequencyHz(khz * 1000)
}
