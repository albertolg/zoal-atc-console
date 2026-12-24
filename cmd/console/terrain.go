package main

import (
	"context"
	"slices"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
)

// startTerrain opens the ground the radar positions keep aircraft above, and
// keeps the tiles near every aircraft read before a controller needs them.
func (c *console) startTerrain(ctx context.Context, data published) (*terrain.Ground, error) {
	wanted := terrain.SceneryUnder(c.cfg.Xplane)
	if c.cfg.Scenery != "" {
		// In front of the installation's own, which still has the areas
		// X-Plane ships apart from the rest of the world.
		wanted = append([]string{c.cfg.Scenery}, wanted...)
	}
	scenery := slices.DeleteFunc(slices.Clone(wanted), func(folder string) bool { return !terrain.HasScenery(folder) })
	if len(scenery) == 0 {
		// Not an error: a console on a machine with no simulator is given the
		// navdata alone, and works to its grid.
		c.log.Warn("no scenery to read the ground from: radar positions use the published grid minimum, one altitude a degree square",
			"looked_in", wanted, "detail", "set -scenery or ZOAL_ATC_SCENERY to the folder holding \"Earth nav data\"")
	}
	ground, err := terrain.New(data.dataset, terrain.GroundConfig{Scenery: scenery, Cache: c.cfg.TerrainCache}, c.log)
	if err != nil {
		return nil, err
	}
	watch, err := terrain.NewWatch(ground, redisstore.NewLevelStore(c.redis), c.streams, terrain.WatchConfig{}, c.log)
	if err != nil {
		return nil, err
	}
	c.log.Info("terrain ready", "scenery", scenery, "cache", c.cfg.TerrainCache)
	go c.workers.run(ctx, "terrain watch", watch.Run)
	return ground, nil
}
