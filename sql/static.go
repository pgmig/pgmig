// Package sql содержит статические страницы встроенного сайта.
package sql

import (
	"embed"
	"io/fs"
	"log/slog"
)

//go:embed */*.sql */*.json
var embedFS embed.FS

// New возвращает встроенную ФС.
func New() fs.FS {
	slog.Info("Using embedded filesystem")
	return embedFS
}
