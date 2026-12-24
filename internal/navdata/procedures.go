package navdata

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// ParseProcedures reads one airport's CIFP file into its published
// procedures. The decoder is internal/cifp; this is its one door out of
// navdata.
func ParseProcedures(text string) []contract.Procedure { return cifp.Parse(text) }

// ParseRunways reads the runways one airport's CIFP file publishes.
func ParseRunways(text string) []contract.Runway { return cifp.Runways(text) }
