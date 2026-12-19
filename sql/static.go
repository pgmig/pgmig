// Package sql provides the SQL packages bundled with the pgmig CLI.
package sql

import (
	"embed"
	"io/fs"
)

//go:generate go run github.com/pgmig/gitinfo/cmd/gitinfo --root=. pgmig

// Embed the package directory recursively, including its generated manifest.
//
//go:embed pgmig
var packages embed.FS

// New returns the embedded SQL packages, rooted above the package names.
func New() fs.FS { return packages }
