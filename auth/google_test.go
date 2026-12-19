package auth

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"amadan.net/rastrillo/rastrillo/lastsignin"
)

// googleDoor is the federated door of an app whose other sign-in is
// Google.
var googleDoor = &FederatedDoor{Provider: lastsignin.ProviderGoogle,
	Href: "/signin/google", Label: "Google"}

var byGoogleAs = &Remembered{Method: lastsignin.MethodFederated,
	Provider: lastsignin.ProviderGoogle, Address: "ada@example.com"}

// An app that signs people in with Google itself remembers it through
// the jar, and the screen reads it back as that provider's door, with
// email under Other ways to sign in.
func TestAGoogleSignInIsRememberedThroughTheJar(t *testing.T) {
	auth, _ := newScreenAuth(t, func(cfg *Config) { cfg.SigninOneWay = true })
	browser := newBrowser()
	response := httptest.NewRecorder()
	auth.RememberJar().Remember(response, lastsignin.Record{
		Method:   lastsignin.MethodFederated,
		Provider: lastsignin.ProviderGoogle, Address: "ada@example.com"})
	browser.apply(response)
	state := stateAt(auth, browser, "/signin")
	if !reflect.DeepEqual(state.Remembered, byGoogleAs) {
		t.Fatalf("Remembered is %+v, want %+v", state.Remembered, byGoogleAs)
	}
	state.Federated = googleDoor
	if got := state.Door(); got != "federated" {
		t.Errorf("a remembered Google opens on %q, want its door", got)
	}
	rows := state.Ways()
	if len(rows) != 1 || rows[0].Way != WayEmail ||
		rows[0].Detail != "ada@example.com" {
		t.Errorf("the chooser lists %+v, want Email with the address", rows)
	}
	state.Federated = oficinaDoor
	if got := state.Door(); got != "link" {
		t.Errorf("with another provider's door it opens on %q, want the "+
			"address's one-tap", got)
	}
}

// ?way=google picks the Google door on a page that has one, and nothing
// on a page whose federated door is another provider's or absent. A
// step-up never opens it.
func TestTheGoogleWayOpensItsDoor(t *testing.T) {
	auth, _ := newScreenAuth(t, func(cfg *Config) { cfg.SigninOneWay = true })
	browser := newBrowser()
	rememberAs(auth, browser, lastsignin.MethodMagicLink, "ada@example.com")
	state := stateAt(auth, browser, "/signin?way=google")
	if state.Way != "google" {
		t.Fatalf("Way is %q, want google", state.Way)
	}
	for name, want := range map[string]struct {
		door *FederatedDoor
		open string
	}{
		"a Google door":      {googleDoor, "federated"},
		"an Oficina ID door": {oficinaDoor, "link"},
		"no federated door":  {nil, "link"},
	} {
		state.Federated = want.door
		if got := state.Door(); got != want.open {
			t.Errorf("%s: ?way=google opens %q, want %q", name, got,
				want.open)
		}
	}
	state.Federated = googleDoor
	if rows := wayNames(state); !reflect.DeepEqual(rows,
		[]SigninWay{WayEmail}) {
		t.Errorf("from the Google door the chooser lists %v", rows)
	}
	reauth := stateAt(auth, browser, "/signin?way=google&reauth=1")
	reauth.Federated = googleDoor
	if got := reauth.Door(); got == "federated" {
		t.Errorf("a step-up opens the Google door")
	}
	for _, way := range wayNames(reauth) {
		if way == "google" {
			t.Errorf("a step-up's chooser offers Google")
		}
	}
}

// Remember alone is not enough after an app's own Google sign-in: an
// address typed earlier in this browser is its attempt, which outranks
// anything remembered as the email field's prefill, and only
// EndAttempt deletes it. With both calls the field is empty for the
// next person; with Remember alone it still shows what was typed.
func TestAGoogleSignInEndsTheAttempt(t *testing.T) {
	auth, _ := newScreenAuth(t, func(cfg *Config) { cfg.SigninOneWay = true })
	record := lastsignin.Record{Method: lastsignin.MethodFederated,
		Provider: lastsignin.ProviderGoogle}
	for name, want := range map[string]struct {
		end   bool
		field string
	}{
		"EndAttempt and Remember": {true, ""},
		"Remember alone":          {false, "eve@example.com"},
	} {
		browser := newBrowser()
		typed := httptest.NewRecorder()
		auth.NoteProblem(typed, "eve@example.com")
		browser.apply(typed)
		response := httptest.NewRecorder()
		if want.end {
			auth.RememberJar().EndAttempt(response)
		}
		auth.RememberJar().Remember(response, record)
		browser.apply(response)
		state := stateAt(auth, browser, "/signin?way=email")
		state.Federated = googleDoor
		if door := state.Door(); door != "ask" {
			t.Fatalf("%s: the email way draws %q, want the field", name,
				door)
		}
		if state.Address != want.field {
			t.Errorf("%s: the field is prefilled with %q, want %q", name,
				state.Address, want.field)
		}
	}
}
