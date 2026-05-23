package web

import "embed"

// Dist embeds the built frontend assets from the dist/ directory.
// Run `npm run build` inside web/ to populate it before `go build`.
//
//go:embed all:dist
var Dist embed.FS
