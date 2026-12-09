// Package web holds the dashboard's static files, embedded in the binary.
package web

import "embed"

//go:embed index.html app.css js fonts icons
var Files embed.FS
