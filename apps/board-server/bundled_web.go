//go:build bundled_web

package boardserver

import "github.com/tomo-x7/mindplane/apps/web"

func init() {
	bundledWeb = web.Bundle()
}
