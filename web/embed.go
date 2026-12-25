package web

import "embed"

//go:embed index.html app.css js
var FS embed.FS
