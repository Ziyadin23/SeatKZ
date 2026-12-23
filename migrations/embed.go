// Package migrations holds the SQL that builds the database.
package migrations

import "embed"

// FS is compiled into the programs, so a server needs no SQL files next to it.
//
//go:embed *.sql
var FS embed.FS
