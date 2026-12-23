// Package migrations contains the versioned Goose migrations.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
