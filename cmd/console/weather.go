package main

import (
	"context"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/weather"
)

// startWeatherService keeps every field's METAR current from X-Plane's
// weather service, with nobody connected (#1226). It is a live console's
// alone: a replay flies the weather its recording carried.
func (c *console) startWeatherService(ctx context.Context) error {
	if !c.cfg.WeatherService {
		c.log.Info("not reading X-Plane's weather service: -weather-service=false")
		return nil
	}
	service, err := weather.NewServiceReader(redisstore.NewWeatherStore(c.redis, 0), weather.ServiceReaderConfig{}, c.log)
	if err != nil {
		return err
	}
	c.log.Info("reading X-Plane's weather service", "manifest", weather.ServiceManifest)
	go c.workers.run(ctx, "weather service", service.Run)
	return nil
}
