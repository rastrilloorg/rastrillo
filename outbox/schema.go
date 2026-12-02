package outbox

import (
	"embed"

	"amadan.net/rastrillo/rastrillo/migrate"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Schema is the rastrillo_outbox table, applied with migrate.Apply
// alongside the app's own sets. It depends on no other package's
// table, so it can sit anywhere in a migrate.Merge.
//
// Times are Unix seconds, so a row compares the same in SQL and in Go.
var Schema = declare(migrate.MustFromFS(migrationFS, "outbox"))
