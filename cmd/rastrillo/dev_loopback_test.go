package main

import (
	"slices"
	"testing"
)

// dev serves on loopback unless told otherwise, so an app with no
// relay logs its sign-in links for the developer and nobody else.
func TestDevServesOnLoopbackUnlessToldWhere(t *testing.T) {
	t.Setenv("PORT", "")
	for _, check := range []struct{ app, want []string }{
		{nil, []string{"-addr", "127.0.0.1:8080"}},
		{[]string{"serve", "-db", "x.db"},
			[]string{"serve", "-db", "x.db", "-addr", "127.0.0.1:8080"}},
		{[]string{"-addr", ":9000"}, []string{"-addr", ":9000"}},
		{[]string{"--addr=:9000"}, []string{"--addr=:9000"}},
		{[]string{"-socket", "/a.sock"}, []string{"-socket", "/a.sock"}},
		{[]string{"sidecar", "run"}, []string{"sidecar", "run"}},
	} {
		if got := onLoopback(check.app); !slices.Equal(got, check.want) {
			t.Errorf("onLoopback(%q) = %q, want %q", check.app, got,
				check.want)
		}
	}
	t.Setenv("PORT", "9000")
	if got := onLoopback(nil); len(got) != 0 {
		t.Errorf("with PORT set, onLoopback(nil) = %q, want nothing", got)
	}
}
