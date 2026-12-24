# conform.toml names the same version.
VERSION := 0.0.0-probe

export CGO_ENABLED = 0
export GOFLAGS = -mod=mod

.PHONY: probe test

probe:
	go build -o .build/probe -ldflags \
		"-X amadan.net/rastrillo/rastrillo.BuildVersion=$(VERSION)" .

test:
	go vet ./...
	go test -count=1 ./...
