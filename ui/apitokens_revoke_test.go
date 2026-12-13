package ui

import (
	"strings"
	"testing"
)

// Tokens that are all revoked or expired leave Revoke all nothing to
// end, so the page lists them without the button.
func TestAPITokensNothingLiveHasNoRevokeAll(t *testing.T) {
	page := tokensPage()
	page.Tokens, page.Agents = page.Tokens[2:], nil
	got := render(t, "api-tokens", tokensData(page))
	if !strings.Contains(got, "rst-tokens-list") {
		t.Fatalf("the dead tokens are not listed:\n%s", got)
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

// An agent connected by OAuth with no live token is still something
// Revoke all ends, so the buttons stay.
func TestAPITokensAConnectedAgentKeepsRevokeAll(t *testing.T) {
	page := tokensPage()
	page.Tokens, page.Agents = page.Tokens[2:], []string{"Claude"}
	got := render(t, "api-tokens", tokensData(page))
	for _, want := range []string{`action="/tokens/revoke-agent"`,
		`action="/tokens/revoke-all"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}
