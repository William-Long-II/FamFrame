package static

import "embed"

//go:embed css js icons vendor manifest.json sw.js
var Files embed.FS
