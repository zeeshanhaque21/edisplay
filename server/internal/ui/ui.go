// Package ui embeds the single-page web app served at /ui/.
package ui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:static
var assets embed.FS

// Handler serves the embedded app. It has no build step: the files in static/ are shipped as written.
func Handler() http.Handler {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}
