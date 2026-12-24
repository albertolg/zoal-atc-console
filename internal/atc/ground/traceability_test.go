package ground_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
)

// docs/ground.md explains the evidence and use_cases.go states what exists now.
// These tests make disagreement between them a build failure.

func groundDocument(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "docs", "ground.md")
	body, err := os.ReadFile(path)
	require.NoError(t, err, "the findings document is the other half of these use cases")
	return string(body)
}

var (
	groundFindingHeading   = regexp.MustCompile(`(?m)^### (G\d+) — `)
	groundMilestoneHeading = regexp.MustCompile(`(?m)^- \*\*(M-G\d+) — `)
)

func groundDocumented(t *testing.T, pattern *regexp.Regexp) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for _, match := range pattern.FindAllStringSubmatch(groundDocument(t), -1) {
		found[match[1]] = true
	}
	require.NotEmpty(t, found)
	return found
}

func TestEveryGroundFindingHasSomewhereToLand(t *testing.T) {
	answered := map[string]bool{}
	for _, entry := range ground.UseCases() {
		for _, finding := range entry.Findings {
			answered[finding] = true
		}
	}

	var orphaned []string
	for finding := range groundDocumented(t, groundFindingHeading) {
		if !answered[finding] {
			orphaned = append(orphaned, finding)
		}
	}
	sort.Strings(orphaned)
	assert.Empty(t, orphaned,
		"docs/ground.md describes these findings and no use case admits to them")
}

func TestGroundCatalogOnlyNamesFindingsThatExist(t *testing.T) {
	written := groundDocumented(t, groundFindingHeading)
	for _, entry := range ground.UseCases() {
		for _, finding := range entry.Findings {
			assert.True(t, written[finding],
				"%s names finding %s, which docs/ground.md does not have",
				entry.ID, finding)
		}
	}
}

func TestUnfinishedGroundWorkIsScheduledOrDeferred(t *testing.T) {
	milestones := groundDocumented(t, groundMilestoneHeading)
	for _, entry := range ground.UseCases() {
		if entry.Status == ground.StatusImplemented {
			continue
		}
		require.NotEmpty(t, entry.Milestone,
			"%s is %s and names no milestone", entry.ID, entry.Status)
		if entry.Status == ground.StatusDeferred {
			assert.Equal(t, "deferred", entry.Milestone,
				"%s is deferred but names an implementation milestone", entry.ID)
			assert.NotEmpty(t, entry.Findings)
			continue
		}
		assert.NotEqual(t, "deferred", entry.Milestone,
			"%s is scheduled work but is marked deferred", entry.ID)
		assert.True(t, milestones[entry.Milestone],
			"%s is scheduled for %s, which docs/ground.md does not define",
			entry.ID, entry.Milestone)
	}
}

func TestFinishedGroundWorkNamesOnlyRealMilestones(t *testing.T) {
	milestones := groundDocumented(t, groundMilestoneHeading)
	for _, entry := range ground.UseCases() {
		if entry.Status != ground.StatusImplemented || entry.Milestone == "" {
			continue
		}
		assert.True(t, milestones[entry.Milestone],
			"%s was closed by %s, which docs/ground.md does not define",
			entry.ID, entry.Milestone)
	}
}
