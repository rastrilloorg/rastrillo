package ui

import (
	"html"
	"html/template"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/lastsignin"
)

// googleGlyph stands in for the mark an app passes. Google's own keeps
// its four colours; the screen lands whatever the app wrote.
const googleGlyph = `<svg viewBox="0 0 48 48" aria-hidden="true" ` +
	`focusable="false"><path fill="#4285F4" d="M4 4h40v40H4z"/></svg>`

var signinGoogle = &auth.FederatedDoor{
	Provider: lastsignin.ProviderGoogle, Href: "/signin/google",
	Label: "Google", Icon: template.HTML(googleGlyph)}

// A browser that last signed in with Google gets Continue with Google,
// with the mark as the app wrote it, and a browser that last used a
// link finds Google in the chooser, at ?way=google.
func TestTheGoogleDoorIsDrawnLikeAnyFederatedDoor(t *testing.T) {
	byGoogle := oneWayState(func(state *auth.SigninState) {
		state.Federated = signinGoogle
		state.Remembered = &auth.Remembered{
			Method:   lastsignin.MethodFederated,
			Provider: lastsignin.ProviderGoogle}
	})
	out := render(t, "signin", signinData(byGoogle))
	want := `<a rst-btn="primary block" href="/signin/google" autofocus>` +
		googleGlyph + `<span>` + html.EscapeString(defaultTf(
		"rastrillo.ui.signin_federated", "name", "Google")) + `</span></a>`
	if !strings.Contains(out, want) {
		t.Errorf("a remembered Google is not %s:\n%s", want, out)
	}
	chooser := oneWayState(func(state *auth.SigninState) {
		state.Federated = signinGoogle
		state.Remembered = remembered("magiclink", "ada@example.com")
		state.Step, state.Way = auth.StepWays, auth.WayEmail
	})
	out = render(t, "signin", signinData(chooser))
	row := `<a rst-btn="block" href="/signin?way=google">` + googleGlyph +
		`<span>Google</span>`
	if !strings.Contains(out, row) {
		t.Errorf("the chooser lacks %s:\n%s", row, out)
	}
}
