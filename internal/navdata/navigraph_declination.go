package navdata

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
)

// The magnetic declination grid from the Navigraph export: one value per whole
// degree of longitude and latitude, longitude-major from 0°E and latitude from
// 90°S, east-positive, for the reference date the export was compiled at.
//
// It is what turns the true course a console computes into the magnetic
// course a controller says and the direction-of-flight rule is written on.
// The runways of a field give the same answer to about five degrees, from the
// numbers painted on them; this is the model those numbers were painted from,
// and it answers over the ocean too.
const (
	declinationColumns = 360
	declinationRows    = 181
)

// ReadNavigraphDeclination reads the grid. A grid of any other shape is an
// export this reader does not understand, and it says so rather than placing
// values at the wrong latitudes.
func ReadNavigraphDeclination(ctx context.Context, path string) ([]float32, error) {
	db, err := openNavigraph(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	var blob []byte
	if err := db.QueryRowContext(ctx, `SELECT mag_var FROM magdecl ORDER BY reference_time DESC LIMIT 1`).Scan(&blob); err != nil {
		return nil, fmt.Errorf("navdata: read declination: %w", err)
	}
	if len(blob) < 4 {
		return nil, fmt.Errorf("navdata: read declination: %d bytes", len(blob))
	}
	count := int(binary.BigEndian.Uint32(blob))
	if count != declinationColumns*declinationRows || len(blob) < 4+4*count {
		return nil, fmt.Errorf("navdata: read declination: %d values in %d bytes, want %d",
			count, len(blob), declinationColumns*declinationRows)
	}
	values := make([]float32, count)
	for i := range values {
		values[i] = math.Float32frombits(binary.BigEndian.Uint32(blob[4+4*i:]))
	}
	return values, nil
}

// declinationAt is the grid read bilinearly at a point.
func declinationAt(values []float32, latitude, longitude float64) (float64, bool) {
	if len(values) != declinationColumns*declinationRows ||
		math.IsNaN(latitude) || math.IsNaN(longitude) || latitude < -90 || latitude > 90 {
		return 0, false
	}
	east := math.Mod(math.Mod(longitude, 360)+360, 360)
	north := latitude + 90
	x0, y0 := int(math.Floor(east)), int(math.Floor(north))
	fx, fy := east-float64(x0), north-float64(y0)
	at := func(x, y int) float64 {
		x = (x%declinationColumns + declinationColumns) % declinationColumns
		y = min(max(y, 0), declinationRows-1)
		return float64(values[x*declinationRows+y])
	}
	// Interpolated as an angle, so a cell straddling ±180 near a pole does not
	// average to nothing.
	unwrap := func(base, value float64) float64 {
		for value-base > 180 {
			value -= 360
		}
		for value-base < -180 {
			value += 360
		}
		return value
	}
	a := at(x0, y0)
	b := unwrap(a, at(x0+1, y0))
	c := unwrap(a, at(x0, y0+1))
	d := unwrap(a, at(x0+1, y0+1))
	value := a*(1-fx)*(1-fy) + b*fx*(1-fy) + c*(1-fx)*fy + d*fx*fy
	return math.Mod(value+540, 360) - 180, true
}

// Variation is the magnetic variation at a point, east-positive. found is
// false where the dataset carries no grid.
func (d *Dataset) Variation(ctx context.Context, latitude, longitude float64) (float64, bool, error) {
	nav, err := d.Navigation(ctx)
	if err != nil {
		return 0, false, err
	}
	value, found := declinationAt(nav.Declination, latitude, longitude)
	return value, found, nil
}
