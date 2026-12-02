package web

import "embed"

//go:embed app.css app.js fonts icons.js img index.html logo.js
var Files embed.FS
