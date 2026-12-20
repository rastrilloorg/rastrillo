module example.com/app

go 1.27.0

replace amadan.net/rastrillo/rastrillo => ../../../..

require (
	amadan.net/rastrillo/rastrillo v0.0.0
	example.com/sibling v0.0.0
	github.com/go-chi/chi/v5 v5.3.2
)

require (
	amadan.net/rastrillo/fiesta/v2 v2.2.2-0.20261219001201-315bb9fc0a70 // indirect
	amadan.net/rastrillo/rastrillo/money v0.2.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/go-json-experiment/json v0.0.0-20260820222146-c27c302e5fc3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/tdewolff/minify/v2 v2.24.19 // indirect
	github.com/tdewolff/parse/v2 v2.8.16 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	modernc.org/libc v1.74.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
	modernc.org/sqlite v1.55.0 // indirect
)

replace example.com/sibling => ../sibling
