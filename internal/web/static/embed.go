package static

import "embed"

//go:embed css js icons manifest.json sw.js
var Files embed.FS
