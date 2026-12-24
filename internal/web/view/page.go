package view

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
)

// The board's page, its script, its styles and the roads it draws, built into
// the binary so a console serves its own board wherever it runs.
//
//go:embed static/*
var staticFiles embed.FS

var assets = func() http.FileSystem {
	root, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic("view: embedded assets: " + err.Error())
	}
	return http.FS(root)
}()

// assetRoute is where the board's files are served (web's router).
const assetRoute = "/dashboard/assets/"

// page is the board's page. On disk it names the files that lie beside it; the
// board has no trailing slash to resolve those names against, so it is served
// naming them by their route.
var page = func() []byte {
	body, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		panic("view: embedded page: " + err.Error())
	}
	for _, attribute := range []string{`href="`, `src="`} {
		body = bytes.ReplaceAll(body, []byte(attribute), []byte(attribute+assetRoute))
	}
	return body
}()

// Board writes the board's page. It is never cached, so a console that has
// been upgraded serves its new board on the next load.
func Board(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8", page)
}

// Asset writes one of the board's files, by its path below the assets folder.
func Asset(c *gin.Context, path string) {
	c.Header("Cache-Control", "no-store")
	c.FileFromFS(path, assets)
}
