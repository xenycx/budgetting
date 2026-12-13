// Package web embeds the Vite build (web/dist) into the Go binary.
// dist/.keep is committed so the embed pattern always matches, even before
// the first `npm run build`; the server then shows a placeholder page.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the build output rooted at dist/.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
