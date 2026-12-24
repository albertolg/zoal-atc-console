package dashboard_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

type chartOf struct{ asked *dashboard.Box }

func (c *chartOf) Chart(_ context.Context, box dashboard.Box) (dashboard.Chart, error) {
	*c.asked = box
	return dashboard.Chart{Airports: []dashboard.ChartAirport{{ICAO: "VVNB", Name: "Noi Bai", Latitude: 21.22, Longitude: 105.81, Major: true}}}, nil
}

// Without a chart source the map is empty rather than broken.
func TestNoChartSourceIsAnEmptyChart(t *testing.T) {
	dash, err := dashboard.New(&fakeFlow{}, &fakePictures{}, dashboard.Config{})
	require.NoError(t, err)
	chart, err := dash.Chart(t.Context(), dashboard.Box{})
	require.NoError(t, err)
	assert.Empty(t, chart.Airports)
}

// The chart is asked for the part of the world in view, at the zoom it is
// shown at.
func TestTheChartIsWhatIsInView(t *testing.T) {
	var asked dashboard.Box
	dash, err := dashboard.New(&fakeFlow{}, &fakePictures{}, dashboard.Config{Charts: &chartOf{asked: &asked}})
	require.NoError(t, err)
	chart, err := dash.Chart(t.Context(), dashboard.Box{South: 20, West: 105, North: 22, East: 107, Zoom: 9})
	require.NoError(t, err)

	assert.Equal(t, dashboard.Box{South: 20, West: 105, North: 22, East: 107, Zoom: 9}, asked)
	require.Len(t, chart.Airports, 1)
	assert.Equal(t, "VVNB", chart.Airports[0].ICAO)
}

// A view across the antimeridian still contains what is on both sides of it.
func TestABoxAcrossTheAntimeridian(t *testing.T) {
	box := dashboard.Box{South: -50, West: 170, North: -30, East: -170}
	assert.True(t, box.Contains(-40, 175))
	assert.True(t, box.Contains(-40, -175))
	assert.False(t, box.Contains(-40, 0))
}
