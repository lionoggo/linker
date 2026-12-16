// Package webui holds the built React UI (web/ -> `make web`). The dist
// directory is generated and committed so Go builds never need Node.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var dist embed.FS

// Handler serves the UI files.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}

//go:embed login.html
var login []byte

// Login is the sign-in page of the LAN web UI (served by the daemon at
// /login; standalone, so it loads before any session exists).
func Login() []byte { return login }
