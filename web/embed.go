// Package web embeds the browser client into the server binary.
package web

import "embed"

//go:embed all:static
var Files embed.FS
