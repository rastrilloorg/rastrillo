// The name is outside amadan.net/rastrillo/rastrillo on purpose: Go then
// refuses an import of anything internal, so the probe can use only what
// an app can.
module conformprobe

go 1.27.0

replace amadan.net/rastrillo/rastrillo => ../..

require (
	amadan.net/rastrillo/rastrillo v0.0.0-00010101000000-000000000000
	// The kit and the shared files. It can raise the SQLite driver above
	// the one that Rastrillo's own go.mod names.
	amadan.net/rastrillo/spec v0.1.0
	github.com/go-chi/chi/v5 v5.3.2
	golang.org/x/net v0.65.0
	gorm.io/gorm v1.31.2
)

require (
	amadan.net/rastrillo/fiesta/v2 v2.7.0 // indirect
	amadan.net/rastrillo/rastrillo/money v0.2.0 // indirect
	github.com/BurntSushi/toml v1.6.0 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/go-json-experiment/json v0.0.0-20260820222146-c27c302e5fc3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/jinzhu/inflection v1.0.0 // indirect
	github.com/jinzhu/now v1.1.5 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/tdewolff/minify/v2 v2.24.19 // indirect
	github.com/tdewolff/parse/v2 v2.8.16 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	gorm.io/plugin/dbresolver v1.6.2 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
	modernc.org/sqlite v1.64.0 // indirect
)

tool amadan.net/rastrillo/spec/cmd/rastrillo-conform
