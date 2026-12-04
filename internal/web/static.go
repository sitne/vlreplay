package web

import (
	"embed"
	"io/fs"
)

//go:generate go run ./wasmbuild

//go:embed all:static
var embeddedStatic embed.FS

func embeddedStaticFS() fs.FS {
	sub, err := fs.Sub(embeddedStatic, "static")
	if err != nil {
		return embeddedStatic
	}
	return sub
}
