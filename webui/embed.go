package webui

import "embed"

//go:embed index.html app.js network.js style.css
var Files embed.FS
