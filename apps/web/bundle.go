//go:build bundled_web

package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var build embed.FS

func Bundle() fs.FS {
	dist, err := fs.Sub(build, "dist")
	if err != nil {
		panic(err)
	}
	return dist
}
