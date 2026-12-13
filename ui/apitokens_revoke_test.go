package ui

import (
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/apitoken"
)

// Tokens that are all revoked or expired leave Revoke all nothing to
// end, so the page lists them without the button.
func TestAPITokensNothingLiveHasNoRevokeAll(t *testing.T) {
	page := tokensPage()
	page.Tokens, page.Agents = page.Tokens[2:], nil
	got := render(t, "api-tokens", tokensData(page))
	for _, id := range []string{"Zp7wN1cH6kLd", "Vb4tG9yK3nMe"} {
		if !strings.Contains(got, "<code>"+id+"</code>") {
			t.Errorf("dead token %s is not listed:\n%s", id, got)
		}
	}
	for _, bad := range []string{"rst-tokens-revoke", "/tokens/revoke-all"} {
		if strings.Contains(got, bad) {
			t.Errorf("no token is live, yet the page renders %q:\n%s",
				bad, got)
		}
	}
	if strings.Contains(got, "rst-empty") {
		t.Errorf("a page with tokens shows the empty state:\n%s", got)
	}
}

// A live token of the person's own, with no agent at all, is something
// Revoke all ends.
func TestAPITokensALivePersonalTokenKeepsRevokeAll(t *testing.T) {
	page := tokensPage()
	page.Tokens, page.Agents = page.Tokens[1:], nil
	got := render(t, "api-tokens", tokensData(page))
	if !strings.Contains(got, `action="/tokens/revoke-all"`) {
		t.Errorf("a live personal token lost Revoke all:\n%s", got)
	}
}

// An agent connected by OAuth with no live token is still something
// Revoke all ends, so the buttons stay, with dead tokens beside it or
// with no token at all.
func TestAPITokensAConnectedAgentKeepsRevokeAll(t *testing.T) {
	page := tokensPage()
	for name, tokens := range map[string][]apitoken.Row{
		"dead tokens": page.Tokens[2:], "no tokens": nil,
	} {
		page.Tokens, page.Agents = tokens, []string{"Claude"}
		got := render(t, "api-tokens", tokensData(page))
		for _, want := range []string{`action="/tokens/revoke-agent"`,
			`action="/tokens/revoke-all"`} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in\n%s", name, want, got)
			}
		}
	}
}

// With Confirm, every revoke is a link to the app's confirm page at
// the revoke's own path, carrying what the POST would, and the page
// itself posts no revoke: the destructive-actions convention. Each
// agent's name is isolated, so "2 Bot" and "Bot 2" never read alike.
func TestAPITokensConfirmLinksEachRevokeToItsPage(t *testing.T) {
	page := tokensPage()
	page.Agents = []string{"Claude", "Nightly & co"}
	data := tokensData(page)
	data["Confirm"] = true
	got := render(t, "api-tokens", data)
	revoke := defaultTf("rastrillo.ui.api_tokens_revoke")
	for _, want := range []string{
		`<a class="rst-danger" href="/tokens/revoke?id=k3Jx9QpL2mWa">` +
			revoke + `…</a>`,
		`<a class="rst-danger" href="/tokens/revoke?id=Qm2vR8sT4xYb">`,
		`<a rst-btn href="/tokens/revoke-agent?agent=Claude"><span>` +
			defaultTf("rastrillo.ui.api_tokens_revoke_agent") +
			`: <bdi>Claude</bdi></span></a>`,
		`<a rst-btn href="/tokens/revoke-agent?agent=Nightly%20%26%20co">`,
		`<a rst-btn="danger" href="/tokens/revoke-all">` +
			defaultTf("rastrillo.ui.api_tokens_revoke_all") + `</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, bad := range []string{`action="/tokens/revoke`,
		`name="id"`} {
		if strings.Contains(got, bad) {
			t.Errorf("Confirm still renders %q:\n%s", bad, got)
		}
	}
}

// A page at / derives /revoke, not //revoke: a link to //revoke is
// another host, so the token's ID would leave the app.
func TestAPITokensAtTheRootKeepsRevokesOnTheSite(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		data := map[string]any{"Page": tokensPage(), "Path": "/",
			"Confirm": confirm}
		got := render(t, "api-tokens", data)
		if strings.Contains(got, `"//`) {
			t.Errorf("confirm %v: a path starts with //:\n%s", confirm, got)
		}
		if !strings.Contains(got, `"/revoke-all"`) {
			t.Errorf("confirm %v: no /revoke-all:\n%s", confirm, got)
		}
	}
}
