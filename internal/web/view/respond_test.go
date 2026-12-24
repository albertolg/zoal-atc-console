package view_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/web/model"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// answered is what a client reads of a handler's answer.
func answered(path string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	engine := gin.New()
	engine.GET("/*path", handler)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

// A script reads JSON whatever happened, a person reads one line of text.
func TestAFailureIsJSONForAScriptAndALineForAPerson(t *testing.T) {
	failed := answered("/", func(c *gin.Context) {
		view.Failed(c, http.StatusServiceUnavailable, errors.New(`dial "redis"`))
	})
	assert.Equal(t, http.StatusServiceUnavailable, failed.Code)
	assert.Equal(t, "application/json", failed.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"error":"dial \"redis\""}`, failed.Body.String())

	text := answered("/", func(c *gin.Context) { view.Text(c, http.StatusBadRequest, "flight is required") })
	assert.Equal(t, http.StatusBadRequest, text.Code)
	assert.Equal(t, "text/plain; charset=utf-8", text.Header().Get("Content-Type"))
	assert.Equal(t, "flight is required\n", text.Body.String())
}

func TestAnAnswerWithNothingToSayStillSendsItsStatus(t *testing.T) {
	empty := answered("/", func(c *gin.Context) { view.Empty(c, http.StatusNoContent) })
	assert.Equal(t, http.StatusNoContent, empty.Code)
	assert.Empty(t, empty.Body.String())

	moved := answered("/", func(c *gin.Context) { view.Redirect(c, http.StatusTemporaryRedirect, "/dashboard") })
	assert.Equal(t, http.StatusTemporaryRedirect, moved.Code)
	assert.Equal(t, "/dashboard", moved.Header().Get("Location"))
}

func TestMetricsAreServedAsTheScraperAsksForThem(t *testing.T) {
	scraped := answered("/", func(c *gin.Context) {
		// A percent sign in a value is text, not a verb.
		view.Metrics(c, model.Metrics{Families: []model.Family{{Name: "atc_up", Kind: "gauge", Help: "100%d up.",
			Samples: []model.Sample{{Value: 0.5}}}}})
	})
	assert.Equal(t, http.StatusOK, scraped.Code)
	assert.Equal(t, "text/plain; version=0.0.4; charset=utf-8", scraped.Header().Get("Content-Type"))
	assert.Equal(t, "# HELP atc_up 100%d up.\n# TYPE atc_up gauge\natc_up 0.5\n", scraped.Body.String())
}

// The page has no trailing slash to resolve a name against, so every file it
// names must be the address that file is served at, or the board is blank.
func TestEveryFileThePageNamesIsServed(t *testing.T) {
	page := answered("/dashboard", view.Board)
	require.Equal(t, http.StatusOK, page.Code)
	assert.Equal(t, "text/html; charset=utf-8", page.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", page.Header().Get("Cache-Control"), "an upgraded console serves its new board")

	named := regexp.MustCompile(`(?:href|src)="([^"?]+)`).FindAllStringSubmatch(page.Body.String(), -1)
	require.NotEmpty(t, named)
	for _, match := range named {
		path, below := strings.CutPrefix(match[1], "/dashboard/assets")
		require.True(t, below, "%s is not where the assets are", match[1])
		asset := answered(path, func(c *gin.Context) { view.Asset(c, c.Param("path")) })
		assert.Equal(t, http.StatusOK, asset.Code, path)
		assert.NotEmpty(t, asset.Body.String(), path)
		assert.Equal(t, "no-store", asset.Header().Get("Cache-Control"), path)
	}
}

func TestAnAssetTheBoardDoesNotHaveIsNotFound(t *testing.T) {
	for _, path := range []string{"/nothing.js", "/../page.go", "/static/dashboard.js"} {
		missing := answered("/", func(c *gin.Context) { view.Asset(c, path) })
		assert.Equal(t, http.StatusNotFound, missing.Code, path)
	}
}
