package connlimit

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestTheNumberOfConnections(t *testing.T) {
	const plenty = 1 << 20
	for name, test := range map[string]struct {
		asked, streams int
		descriptors    uint64
		want           int
		warning        string
	}{
		"the default":            {0, 0, plenty, 4096, ""},
		"beside a hub":           {0, 1000, plenty, 4096, ""},
		"beside a large hub":     {0, 9000, plenty, 18000, ""},
		"the app's own":          {20000, 0, plenty, 20000, ""},
		"few descriptors":        {0, 0, 1024, 896, ""},
		"more than there are":    {5000, 0, 1024, 896, "raise that limit"},
		"fewer than the streams": {800, 1000, plenty, 800, "streams alone"},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			got := mostOf(test.asked, test.streams, test.descriptors,
				slog.New(slog.NewTextHandler(&log, nil)))
			if got != test.want {
				t.Errorf("%d connections, want %d", got, test.want)
			}
			if test.warning == "" && log.Len() > 0 ||
				!strings.Contains(log.String(), test.warning) {
				t.Errorf("logged %q, want %q", log.String(), test.warning)
			}
		})
	}
}

func TestOnlyTheFrameworksOwnProbesAreAlwaysAnswered(t *testing.T) {
	plain, under := Probes(""), Probes("/acme")
	for _, test := range []struct {
		probe        func(*http.Request) bool
		method, path string
		want         bool
	}{
		{plain, "GET", "/healthz?a=b", true},
		{plain, "HEAD", "/api/version", true},
		{plain, "POST", "/healthz", false},
		{plain, "GET", "/healthz/", false},
		{plain, "GET", "/acme/healthz", false},
		{under, "GET", "/acme/healthz", true},
		{under, "GET", "/api/version", true},
		{under, "GET", "/other/healthz", false},
	} {
		request, err := http.NewRequest(test.method, test.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := test.probe(request); got != test.want {
			t.Errorf("%s %s: %v, want %v",
				test.method, test.path, got, test.want)
		}
	}
}
