package delivery_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// Progress on this controller is tracked in two places, and they drifted.
//
// docs/delivery.md holds the findings, the procedure each cites and the
// argument. use_cases.go holds what a pilot does and does not get today. Both are
// worth having: one is the case for doing the work and the other is the state
// of it. What is not worth having is two of them disagreeing — and they did.
// The use cases named none of the audit's findings, called the altimeter
// implemented while an hour-old observation is dropped in silence, and still
// said Tower and Departure did not exist months after all seven landed.
//
// So the link is mechanical. A finding with nowhere to land fails here, a
// use case pointing at a finding nobody wrote fails here, and unscheduled
// work that nobody has deferred fails here.

// findingsNotAboutThisController are the entries in the document that are not
// statements about what Delivery does, with the reason each is exempt. Anything
// not listed needs a use case.
var findingsNotAboutThisController = map[string]string{
	"D1": "a runtime commit defect that happened to surface here, fixed in #582",
	"D40": "Ground discarding the handoff it is sent. Delivery's half — telling the " +
		"next position what it cleared — is DEL-STRIP-001; what Ground reads off " +
		"the strip belongs to Ground's own hardening pass",
	"D45": "the configured provider not reproducing its own answer for identical " +
		"input at temperature 0. It bounds what any controller's corpus can " +
		"assert, and the decode it would be fixed in is internal/llm's",
	"D46": "a readback reminder arriving on top of the readback it was waiting " +
		"for. The timer is internal/activation's, and not firing one for a " +
		"flight whose turn is already in the pipeline needs a fact about " +
		"routing that no controller can see",
}

func deliveryDocument(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "docs", "delivery.md")
	body, err := os.ReadFile(path)
	require.NoError(t, err, "the findings document is the other half of these use cases")
	return string(body)
}

var (
	findingHeading   = regexp.MustCompile(`(?m)^### (D\d+) — `)
	milestoneHeading = regexp.MustCompile(`(?m)^- \*\*(M-D\d+) — `)
)

func documented(t *testing.T, pattern *regexp.Regexp) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for _, match := range pattern.FindAllStringSubmatch(deliveryDocument(t), -1) {
		found[match[1]] = true
	}
	require.NotEmpty(t, found)
	return found
}

func TestEveryFindingHasSomewhereToLand(t *testing.T) {
	answered := map[string]bool{}
	for _, entry := range delivery.UseCases() {
		for _, finding := range entry.Findings {
			answered[finding] = true
		}
	}

	var orphaned []string
	for finding := range documented(t, findingHeading) {
		if answered[finding] || findingsNotAboutThisController[finding] != "" {
			continue
		}
		orphaned = append(orphaned, finding)
	}
	sort.Strings(orphaned)
	assert.Empty(t, orphaned,
		"docs/delivery.md describes these and no use case admits to them; add a "+
			"use case naming each, or exempt it with the reason it is not about "+
			"this controller")
}

func TestTheCatalogOnlyNamesFindingsThatExist(t *testing.T) {
	written := documented(t, findingHeading)
	for _, entry := range delivery.UseCases() {
		for _, finding := range entry.Findings {
			assert.True(t, written[finding],
				"%s names finding %s, which docs/delivery.md does not have",
				entry.ID, finding)
		}
	}
	for finding, reason := range findingsNotAboutThisController {
		assert.True(t, written[finding],
			"finding %s is exempted here (%s) but no longer exists in the document",
			finding, reason)
	}
}

func TestUnfinishedWorkIsEitherScheduledOrDeferred(t *testing.T) {
	milestones := documented(t, milestoneHeading)
	for _, entry := range delivery.UseCases() {
		if entry.Implemented {
			continue
		}
		require.NotEmpty(t, entry.Milestone,
			"%s is not implemented and names no milestone: work that is neither "+
				"scheduled nor deferred is work nobody has decided about", entry.ID)
		if entry.Milestone == "deferred" {
			assert.NotEmpty(t, entry.Findings,
				"%s is deferred, so the document has to say why", entry.ID)
			continue
		}
		assert.True(t, milestones[entry.Milestone],
			"%s is scheduled for %s, which is not a milestone in docs/delivery.md",
			entry.ID, entry.Milestone)
	}
}

// A finished use case still says which milestone finished it, so the document
// and the code agree about what has already been done.
func TestFinishedWorkNamesTheMilestoneThatFinishedIt(t *testing.T) {
	milestones := documented(t, milestoneHeading)
	for _, entry := range delivery.UseCases() {
		if !entry.Implemented || entry.Milestone == "" {
			continue
		}
		assert.True(t, milestones[entry.Milestone],
			"%s was closed by %s, which is not a milestone in docs/delivery.md",
			entry.ID, entry.Milestone)
	}
}
