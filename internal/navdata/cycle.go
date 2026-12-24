package navdata

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Cycle is the navigation data cycle an installation is on.
//
// It is part of the dataset identity because two installations can hold
// byte-identical scenery and different procedures, and a controller issuing a
// clearance off last cycle's data is issuing a clearance that no longer exists.
type Cycle struct {
	// AIRAC is the four-digit cycle, "2608" being the eighth cycle of 2026.
	AIRAC    string `json:"airac,omitempty"`
	Revision string `json:"revision,omitempty"`
	Name     string `json:"name,omitempty"`
	// ValidFrom and ValidTo are as written in cycle_info.txt, which is a human
	// document. They are carried for operators to read, never parsed into a
	// decision: an expired cycle is a thing to warn about, not a reason for a
	// console to refuse to talk to a pilot already in the air.
	ValidFrom string `json:"valid_from,omitempty"`
	ValidTo   string `json:"valid_to,omitempty"`
}

// Known reports whether the installation said what cycle it is on. A shipped
// installation with no cycle installed over it does not, and the dataset is
// then identified by its file hashes alone.
func (c *Cycle) Known() bool { return strings.TrimSpace(c.AIRAC) != "" }

func (c *Cycle) String() string {
	if !c.Known() {
		return "unknown"
	}
	if c.Revision != "" {
		return c.AIRAC + " rev " + c.Revision
	}
	return c.AIRAC
}

// ReadCycle reads the installed navigation cycle.
//
// cycle.json is the machine-readable answer and cycle_info.txt is the note the
// cycle publisher left for a human. Neither is required.
func ReadCycle(root string) Cycle {
	var cycle Cycle
	body, err := os.ReadFile(filepath.Join(root, "Custom Data", "cycle.json"))
	if err == nil {
		var file struct {
			Cycle    string `json:"cycle"`
			Revision string `json:"revision"`
			Name     string `json:"name"`
		}
		if json.Unmarshal(body, &file) == nil {
			cycle.AIRAC, cycle.Revision, cycle.Name = file.Cycle, file.Revision, file.Name
		}
	}
	readCycleInfo(filepath.Join(root, "Custom Data", "cycle_info.txt"), &cycle)
	return cycle
}

// readCycleInfo fills in what cycle.json did not say. The file is a block of
// "Label : value" lines with a licence notice after it.
func readCycleInfo(path string, cycle *Cycle) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		label, value, found := strings.Cut(scanner.Text(), ":")
		if !found {
			continue
		}
		label = strings.ToLower(strings.Join(strings.Fields(label), " "))
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		switch label {
		case "airac cycle":
			if cycle.AIRAC == "" {
				cycle.AIRAC = value
			}
		case "version":
			if cycle.Revision == "" {
				cycle.Revision = value
			}
		case "valid (from/to)":
			from, to, split := strings.Cut(value, "-")
			if split {
				cycle.ValidFrom, cycle.ValidTo = strings.TrimSpace(from), strings.TrimSpace(to)
			}
		}
	}
}

// Describe renders the cycle for an operator.
func (c *Cycle) Describe() string {
	if !c.Known() {
		return "no navigation cycle installed; using the data X-Plane shipped"
	}
	if c.ValidFrom != "" && c.ValidTo != "" {
		return fmt.Sprintf("AIRAC %s, valid %s to %s", c.String(), c.ValidFrom, c.ValidTo)
	}
	return "AIRAC " + c.String()
}
