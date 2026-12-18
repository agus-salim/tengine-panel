package web

import "embed"

//go:embed templates/*.html assets/css/*.css assets/js/*.js assets/fonts/*.woff2
var FS embed.FS
