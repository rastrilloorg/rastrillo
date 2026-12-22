module amadan.net/rastrillo/rastrillo/hack/moneycldr

go 1.27.0

replace (
	amadan.net/rastrillo/rastrillo => ../..
	amadan.net/rastrillo/rastrillo/money => ../../money
)

require (
	amadan.net/rastrillo/rastrillo v0.0.0
	amadan.net/rastrillo/rastrillo/money v0.2.0
	golang.org/x/text v0.45.0
)
