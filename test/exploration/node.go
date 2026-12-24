package exploration

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

type memory struct {
	Body    json.RawMessage
	Version uint64
	Worked  uint64
}

type timer struct {
	Station string
	Change  contract.TimerChange
}

type delivery struct {
	Station string
	ID      string
	// Flags are what the pilot learns from it, once it has played, and
	// Unlearnt what it takes back.
	Flags    []string
	Unlearnt []string
}

type awaiting struct {
	From    string
	Effect  contract.CoordinationEffect
	Replies []Reply
}

type node struct {
	roles      map[string]memory
	shared     []byte
	place      string
	tuned      string
	timers     []timer
	deliveries []delivery
	awaiting   []awaiting
	flags      map[string]bool
	turns      uint64
	clock      time.Time
	seq        uint64
	interested map[string]bool
	// idle counts the position reports in a row with nothing else between
	// them.
	idle int

	// The tuned position's menu, drawn once.
	drawn     bool
	drawnOK   bool
	drawnMenu contract.Menu

	// digest is the state's identity, worked out by the worker that made it.
	digest [32]byte
	packed []byte

	parent *node
	step   Step
	depth  int
	id     int
}

// release drops a state's memory once it has been expanded. Its successors
// hold their own copies, and a trace needs only the steps.
func (n *node) release() {
	n.roles, n.shared, n.timers, n.deliveries, n.awaiting = nil, nil, nil, nil, nil
	n.interested, n.drawnMenu, n.packed, n.flags = nil, contract.Menu{}, nil, nil
}

func splitList(joined string) []string {
	if joined == "" {
		return nil
	}
	return strings.Split(joined, ",")
}

// packed is a state's memories while it waits to be expanded. A whole flight
// keeps hundreds of thousands of states waiting at once, each holding every
// position's memory as JSON, which compresses tenfold.
type packedMemory struct {
	Roles      map[string]memory `json:"r"`
	Shared     []byte            `json:"s"`
	Timers     []timer           `json:"t,omitempty"`
	Deliveries []delivery        `json:"d,omitempty"`
	Awaiting   []awaiting        `json:"a,omitempty"`
	Flags      map[string]bool   `json:"f,omitempty"`
	Interested map[string]bool   `json:"i,omitempty"`
}

func (n *node) pack() {
	var buffer bytes.Buffer
	writer, _ := flate.NewWriter(&buffer, flate.BestSpeed)
	if err := json.NewEncoder(writer).Encode(packedMemory{
		Roles: n.roles, Shared: n.shared, Timers: n.timers, Deliveries: n.deliveries,
		Awaiting: n.awaiting, Flags: n.flags, Interested: n.interested,
	}); err != nil {
		panic(fmt.Sprintf("exploration: pack state: %v", err))
	}
	_ = writer.Close()
	n.packed, n.roles, n.shared = buffer.Bytes(), nil, nil
	n.timers, n.deliveries, n.awaiting, n.flags, n.interested = nil, nil, nil, nil, nil
	n.drawn, n.drawnOK, n.drawnMenu = false, false, contract.Menu{}
}

func (n *node) unpack() {
	if n.packed == nil {
		return
	}
	var memories packedMemory
	if err := json.NewDecoder(flate.NewReader(bytes.NewReader(n.packed))).Decode(&memories); err != nil {
		panic(fmt.Sprintf("exploration: unpack state: %v", err))
	}
	n.roles, n.shared, n.packed = memories.Roles, memories.Shared, nil
	n.timers, n.deliveries, n.awaiting = memories.Timers, memories.Deliveries, memories.Awaiting
	n.flags, n.interested = memories.Flags, memories.Interested
	if n.roles == nil {
		n.roles = map[string]memory{}
	}
	if n.flags == nil {
		n.flags = map[string]bool{}
	}
	if n.interested == nil {
		n.interested = map[string]bool{}
	}
}

func waitingFrom(n *node) waiting {
	return waiting{
		ID: int32(n.id), Depth: int32(n.depth), Place: n.place, Tuned: n.tuned,
		Turns: n.turns, Clock: n.clock, Seq: n.seq, Idle: n.idle, Packed: n.packed,
	}
}

func (w *waiting) node() *node {
	return &node{
		id: int(w.ID), depth: int(w.Depth), place: w.Place, tuned: w.Tuned,
		turns: w.Turns, clock: w.Clock, seq: w.Seq, idle: w.Idle, packed: w.Packed,
	}
}

func (e *explorer) clone(n *node) *node {
	next := *n
	next.drawn, next.drawnOK, next.drawnMenu = false, false, contract.Menu{}
	next.roles = map[string]memory{}
	for k, v := range n.roles {
		next.roles[k] = v
	}
	next.flags = map[string]bool{}
	for k, v := range n.flags {
		next.flags[k] = v
	}
	next.interested = map[string]bool{}
	for k, v := range n.interested {
		next.interested[k] = v
	}
	next.timers = append([]timer(nil), n.timers...)
	next.deliveries = append([]delivery(nil), n.deliveries...)
	next.awaiting = append([]awaiting(nil), n.awaiting...)
	next.parent = n
	return &next
}
