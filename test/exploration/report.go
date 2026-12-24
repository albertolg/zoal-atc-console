package exploration

import (
	"fmt"
	"strings"
)

// Step is one event on the way to a state.
type Step struct {
	Event string   `json:"event"`
	Said  []string `json:"said,omitempty"`
}

// DeadEnd is a state the flight cannot finish from.
type DeadEnd struct {
	Signature string
	Trace     []Step
	Menu      []string
	Pending   []string
	Count     int
}

// Failure is an input a module refused to handle or a menu it could not draw.
type Failure struct {
	Error string
	Trace []Step
}

// Report is what an exploration found.
type Report struct {
	States    int
	Edges     int
	Goals     int
	Complete  bool
	DeadEnds  []DeadEnd
	Failures  []Failure
	Unreached []string
	// Crowded is where an incomplete search spent its states: how many it
	// held at each place and tuned position, and the deepest, which is what
	// says which part of the console the space would not close in.
	Crowded []string
	// Finish is a shortest path to a finished state: the leg flown the plain
	// way, which is where the next leg can begin.
	Finish []Step
	// Leftovers is what a session ending left behind (Console.Ending), one
	// entry for each kind, with a shortest path to it.
	Leftovers []Leftover
}

// Leftover is something a flight's session ending left behind.
type Leftover struct {
	What  string
	Trace []Step
	Count int
}

// String writes a report for a test log.
func (r *Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d states, %d transitions, %d finished, complete=%t\n", r.States, r.Edges, r.Goals, r.Complete)
	for _, failure := range r.Failures {
		fmt.Fprintf(&b, "\nFAILURE %s\n", failure.Error)
		writeTrace(&b, failure.Trace)
	}
	for _, dead := range r.DeadEnds {
		fmt.Fprintf(&b, "\nDEAD END (%d states) %s\n", dead.Count, dead.Signature)
		writeTrace(&b, dead.Trace)
	}
	for _, line := range r.Crowded {
		fmt.Fprintf(&b, "  %s\n", line)
	}
	if len(r.Unreached) > 0 {
		fmt.Fprintf(&b, "\nnever reached: %s\n", strings.Join(r.Unreached, ", "))
	}
	return b.String()
}

func writeTrace(b *strings.Builder, steps []Step) {
	for i, step := range steps {
		fmt.Fprintf(b, "  %2d. %s\n", i+1, step.Event)
		for _, said := range step.Said {
			fmt.Fprintf(b, "        %s\n", said)
		}
	}
}
