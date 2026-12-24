package view

import (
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

// Board writes the board's page. It is never cached, so a console that has
// been upgraded serves its new board on the next load.
func Board(c *gin.Context) {
	body, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		Text(c, http.StatusInternalServerError, "dashboard unavailable")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8", body)
}

// Asset writes one of the board's files, by its path below the assets folder.
func Asset(c *gin.Context, path string) {
	c.Header("Cache-Control", "no-store")
	c.FileFromFS(path, assets)
}
