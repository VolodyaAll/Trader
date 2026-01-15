// Package web provides web server functionality for the application.
package web

import "embed"

//go:embed templates/*.html
var templatesFS embed.FS
