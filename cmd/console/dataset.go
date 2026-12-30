package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// published is the simulator's data as the console reads it: the active
// dataset, and the position directory over it.
//
// One directory, read by several components for different questions. Routing
// asks which controller a pilot reached; a controller asks what another
// position transmits on, so that "contact Ground one two one point niner" is
// the chart read aloud.
type published struct {
	dataset   *navdata.Dataset
	directory *routing.Directory
}

// openDataset builds the dataset from the X-Plane installation if this cycle
// has not been built yet, and opens the active one. It comes before anything
// that reads it, because a console that answers a pilot without knowing the
// field they are on has nothing useful to say.
func (c *console) openDataset(ctx context.Context) (published, error) {
	if strings.TrimSpace(c.cfg.Xplane) == "" {
		return published{}, fmt.Errorf(
			"the console needs an X-Plane installation to build navdata from\n\nPoint at one with:  -xplane \"/path/to/X-Plane 12\"")
	}
	datasets := redisstore.NewNavdataStore(c.redis, 0, 0)
	builder, err := navdata.NewBuilder(datasets, c.cfg.Instance, c.log)
	if err != nil {
		return published{}, err
	}
	result, err := builder.Ensure(ctx, c.cfg.Xplane)
	if err != nil {
		return published{}, err
	}
	c.log.Info("navdata dataset ready",
		"dataset_id", result.Manifest.DatasetID, "cycle", result.Manifest.Cycle.Describe(),
		"built", result.Built, "counts", result.Manifest.Counts)

	// Everything downstream reads the active dataset rather than the folder,
	// so a console whose build was another instance's still works it.
	dataset, err := navdata.Open(ctx, datasets)
	if err != nil {
		return published{}, fmt.Errorf("open the navdata dataset: %w", err)
	}
	cycle := dataset.Manifest().Cycle
	c.log.Info("navdata dataset opened",
		"dataset_id", dataset.Manifest().DatasetID, "cycle", cycle.Describe())

	directory, err := routing.NewDirectory(dataset, routing.DirectoryConfig{
		Filed: redisstore.NewFlightPlanStore(c.redis, 0),
	})
	if err != nil {
		return published{}, err
	}
	return published{dataset: dataset, directory: directory}, nil
}
