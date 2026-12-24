package controller

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// GuideURL is where the pilot's guide is published. It is Markdown in the
// plugin repository (zoal-atc guide/), built by MkDocs and deployed to GitHub
// Pages on every push to its main, so it carries screenshots without building
// them into this binary and can be read when no console is running (#1198).
const GuideURL = "https://x-z7a.github.io/zoal-atc/"

// guidePages are the pages the console used to serve at /docs/{slug}, so a
// link written before the move still lands on the page it meant. Quick start
// is the guide's front page.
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
