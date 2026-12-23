// Package web embeds the compiled React frontend into the binary.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
