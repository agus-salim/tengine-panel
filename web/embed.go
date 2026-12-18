package web

import "embed"

//go:embed templates/*.html assets/css/*.css assets/js/*.js
var FS embed.FS
