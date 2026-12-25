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

// Threshold is one published runway end and its elevation.
type Threshold = cifp.Threshold

// ParseThresholds reads every runway end one airport's CIFP file publishes,
// with its elevation.
func ParseThresholds(text string) []Threshold { return cifp.Thresholds(text) }
