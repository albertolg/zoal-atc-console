package center_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
)

// notData are the ports a pilot's question can never be answered from, and
// why. Everything else a controller is handed is data the console holds, and
// the open tier has to be able to reach it.
var notData = map[string]string{
	// Center is not handed the ground until it keeps aircraft above it, and
	// its tool comes with that (docs/architecture/terrain.md, step 3).
	"Terrain":        "not yet read",
	"Model":          "the language model itself",
	"Settings":       "the operator's switches",
	"VariedPhrasing": "configuration: how the roles say what carries no instruction",
	"Runways":        "writes: takes and releases runway holds",
	"Codes":          "writes: leases transponder codes",
	"Zones":          "writes: reserves surface zones",
	"Stands":         "writes: holds and releases stands",
}

// Every read-only port is read by one of Center's open tools. Asked how long
// Boston's longest runway is, Center had eight tools drawn around questions and
// none could see a runway, though the console holds them; coverage is checked
// here so a port added later cannot be forgotten the same way.
func TestTheOpenTierReachesEveryPortThatHoldsData(t *testing.T) {
	reads := center.OpenReads()
	deps := reflect.TypeFor[roles.Dependencies]()
	for field := range deps.Fields() {
		name := field.Name
		if _, skip := notData[name]; skip {
			continue
		}
		assert.Contains(t, reads, name, "port %s holds data no open tool reads", name)
	}
	for name := range reads {
		_, known := deps.FieldByName(name)
		assert.True(t, known, "OpenReads names %s, which is not a port", name)
	}
}
