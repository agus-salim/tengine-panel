package web

import "embed"

//go:embed templates/*.html assets/css/*.css assets/js/*.js assets/fonts/*.woff2 assets/img/*.svg
var FS embed.FS
