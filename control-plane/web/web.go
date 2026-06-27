// Package web holds the embedded static viewer UI.
package web

import "embed"

//go:embed *.html
var FS embed.FS
