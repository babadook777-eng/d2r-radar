// Package web embeds the static D2R radar dashboard assets.
//
// The HTTP server can mount either Assets directly or Handler:
//
//	mux.Handle("/dashboard/", http.StripPrefix("/dashboard/", web.Handler()))
//	// or: http.FileServer(http.FS(web.Assets))
package web

import (
	"embed"
	"net/http"
)

// Assets holds the self-contained dashboard files at the filesystem root
// (index.html, styles.css, app.js). It is exported so the host HTTP package can
// mount it at any route without touching game-server integration code.
//
//go:embed index.html styles.css app.js docs.html docs.css docs.js
var Assets embed.FS

// Handler serves the embedded dashboard files. Mount it behind StripPrefix when
// serving under a non-root prefix; index.html references assets relatively.
func Handler() http.Handler {
	return http.FileServer(http.FS(Assets))
}
