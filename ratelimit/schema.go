package ratelimit

import (
	"embed"

	"amadan.net/rastrillo/rastrillo/migrate"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Schema is the table the counts live in. It goes in the app's
// BootSchema, never in its Schema.
var Schema = migrate.MustFromFS(migrationFS, "ratelimit").
	Declare(migrate.Data{
		Name: "ratelimit_hits",
		Key:  []string{"rowid"},
		Kind: migrate.Personal,
		NotAudited: "rate-limit counts keyed by client address and " +
			"target",
		Erase: migrate.EraseKeep,
		KeepReason: "counts for the window only, deleted by Sweep as " +
			"they expire",
	})
