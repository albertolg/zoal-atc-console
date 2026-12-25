package controller

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// GuideURL is where the pilot's guide is published. Its source is Markdown in
// the plugin repository (zoal-atc guide/), built by MkDocs and deployed to
// GitHub Pages, so it can be read when no console is running.
const GuideURL = "https://x-z7a.github.io/zoal-atc/"

// guidePages maps each /docs/{slug} to its page in the published guide, so old
// links keep working. Quick start is the guide's front page.
var guidePages = map[string]string{
	"quick-start":   "",
	"using-atc":     "using-atc/",
	"limitations":   "limitations/",
	"other-traffic": "other-traffic/",
	"about":         "about/",
}

// Guide keeps /docs as the address a pilot was given, and sends it to the
// published guide. It is public: it shows nothing the facility can see.
func Guide(c *gin.Context) {
	target := GuideURL
	if slug := strings.TrimSuffix(c.Param("slug"), "/"); slug != "" {
		page, ok := guidePages[slug]
		if !ok {
			view.Text(c, http.StatusNotFound, "404 page not found")
			return
		}
		target += page
	}
	view.Redirect(c, http.StatusMovedPermanently, target)
}
