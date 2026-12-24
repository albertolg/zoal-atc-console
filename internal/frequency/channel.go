package frequency

import (
	"fmt"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// FromMHz confines the shipped wire protocol's floating-point representation
// to one adapter boundary.
func FromMHz(mhz float64) (contract.FrequencyHz, error) {
	if math.IsNaN(mhz) || mhz < 0 || mhz*1_000_000 >= 1<<63 {
		return 0, fmt.Errorf("frequency: invalid MHz value %v", mhz)
	}
	return contract.FrequencyHz(math.Round(mhz * 1_000_000)), nil
}

func MHz(hz contract.FrequencyHz) float64 { return float64(hz) / 1_000_000 }
