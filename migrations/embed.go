// Package migrations embeds the versioned SQL files, so every binary carries its schema.
package migrations

import "embed"

// FS holds the *.sql files, applied in order by goose.
//
//go:embed *.sql
var FS embed.FS
