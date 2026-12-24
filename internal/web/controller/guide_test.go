package controller_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/web"
	"github.com/x-z7a/zoal-atc-console/internal/web/controller"
)

// A link a pilot kept from when the console served the guide still lands on
// its page. One that was never a page is not sent to a guess.
func TestAnOldGuideLinkLandsOnItsPage(t *testing.T) {
	handler := web.New(web.Router{}, nil)
	for path, page := range map[string]string{
		"/docs": "", "/docs/quick-start": "", "/docs/using-atc": "using-atc/", "/docs/about": "about/",
	} {
		moved := get(t, handler, path)
		assert.Equal(t, http.StatusMovedPermanently, moved.Code, path)
		assert.Equal(t, controller.GuideURL+page, moved.Header().Get("Location"), path)
	}
	missing := get(t, handler, "/docs/evil.example")
	assert.Equal(t, http.StatusNotFound, missing.Code)
	assert.Empty(t, missing.Header().Get("Location"))
}
