package evledgerv2

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var embeddedWeb embed.FS

// WebFS returnerer roden af den indlejrede produktions-frontend (web/dist).
func WebFS() fs.FS {
	sub, err := fs.Sub(embeddedWeb, "web/dist")
	if err != nil {
		return embeddedWeb
	}
	return sub
}
