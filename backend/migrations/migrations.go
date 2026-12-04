// Package migrations embeds the forward-only SQL migrations.
//
// Each member adds files only inside their own number range, so two branches never
// touch the same file: M1 uses 0001-0099, M2 uses 0100-0199, M3 uses 0200-0299.
// Files are applied in lexical order. The runner tolerates out-of-order arrival
// (e.g. 0201 merged before 0101) because it tracks every applied file by name.
package migrations

import "embed"

// FS holds every *.sql file in this directory.
//
//go:embed *.sql
var FS embed.FS
