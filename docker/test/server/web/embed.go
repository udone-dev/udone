// Package web is the site that udone builds into dist.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
