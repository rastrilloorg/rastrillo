package ui

import (
	"html"
	"html/template"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/lastsignin"
)

// oficinaGlyph stands in for the glyph estilo passes: inline SVG in
// currentColor, hidden from assistive technology.
const oficinaGlyph = `<svg viewBox="0 0 24 24" aria-hidden="true" ` +
	`focusable="false"><rect x="4" y="4" width="16" height="16"/></svg>`

var signinOficina = &auth.FederatedDoor{
	Provider: lastsignin.ProviderOficina, Href: "/signin/oficina",
	Label: "Oficina ID", Icon: template.HTML(oficinaGlyph)}

// oneWayState is the state an app on the one-way screen fills, with
// mut applied.
func oneWayState(mut func(*auth.SigninState)) auth.SigninState {
	st := auth.SigninState{Step: auth.StepAsk, OneWay: true,
		SigninPath: "/signin", Federated: signinOficina}
	mut(&st)
	if st.Remembered != nil && st.Step == auth.StepAsk {
		st.Step = auth.StepReturning
	}
	return st
}

// oneWayStates is every door the one-way screen draws: an app's, with
// Oficina ID, and id.*'s, with passkeys and no federated door.
func oneWayStates() []struct {
	name string
	st   auth.SigninState
} {
	oficina := &auth.Remembered{Method: lastsignin.MethodFederated,
		Provider: lastsignin.ProviderOficina, Address: "ada@example.com"}
	link := remembered("magiclink", "ada@example.com")
	kay := remembered("keymail", "kay@example.org")
	pk := remembered("passkey", "")
	idStar := func(st *auth.SigninState) {
		st.Federated, st.Passkey = nil, signinDoor
	}
	return []struct {
		name string
		st   auth.SigninState
	}{
		{"app, nothing", oneWayState(func(st *auth.SigninState) {})},
		{"app, Oficina ID", oneWayState(func(st *auth.SigninState) {
			st.Remembered = oficina
		})},
		{"app, a link", oneWayState(func(st *auth.SigninState) {
			st.Remembered = link
		})},
		{"app, Keymail", oneWayState(func(st *auth.SigninState) {
			st.Remembered = kay
		})},
		{"app, email chosen", oneWayState(func(st *auth.SigninState) {
			st.Way = auth.WayEmail
		})},
		{"app, the chooser", oneWayState(func(st *auth.SigninState) {
			st.Remembered, st.Step = oficina, auth.StepWays
		})},
		{"app, the chooser, nothing", oneWayState(func(st *auth.SigninState) {
			st.Step = auth.StepWays
		})},
		{"app, sent", oneWayState(func(st *auth.SigninState) {
			st.Remembered, st.Step = link, auth.StepSent
			st.SentTo = "ada@example.com"
		})},
		{"app, refused", oneWayState(func(st *auth.SigninState) {
			st.Remembered = link
			st.AppProblem = &auth.AppProblem{
				Text: "ada@example.com can't use Docs.", Ask: true}
		})},
		{"app, rate", oneWayState(func(st *auth.SigninState) {
			st.Remembered, st.Problem = oficina, auth.ProblemRate
		})},
		{"app, address", oneWayState(func(st *auth.SigninState) {
			st.Problem, st.Address = auth.ProblemAddress, "ada@example"
		})},
		{"app, keymail failed", oneWayState(func(st *auth.SigninState) {
			st.Remembered, st.Problem = kay, auth.ProblemKeymail
			st.Force = true
		})},
		{"app, reauth", oneWayState(func(st *auth.SigninState) {
			st.Remembered, st.Problem = oficina, auth.ProblemReauth
		})},
		{"id, nothing", oneWayState(idStar)},
		{"id, a passkey", oneWayState(func(st *auth.SigninState) {
			idStar(st)
			st.Remembered = pk
		})},
		{"id, a link", oneWayState(func(st *auth.SigninState) {
			idStar(st)
			st.Remembered = link
		})},
		{"id, passkey chosen", oneWayState(func(st *auth.SigninState) {
			idStar(st)
			st.Remembered, st.Way = link, auth.WayPasskey
		})},
		{"id, the chooser", oneWayState(func(st *auth.SigninState) {
			idStar(st)
			st.Remembered, st.Step = pk, auth.StepWays
		})},
		{"email only, Keymail", oneWayState(func(st *auth.SigninState) {
			st.Federated, st.Remembered = nil, kay
		})},
		{"app, an authenticator", oneWayState(func(state *auth.SigninState) {
			secretDoors(state)
			state.Remembered = remembered("totp", "ada@example.com")
			state.Address = "ada@example.com"
		})},
		{"app, a passphrase", oneWayState(func(state *auth.SigninState) {
			secretDoors(state)
			state.Remembered = remembered("passphrase", "ada@example.com")
			state.Address = "ada@example.com"
		})},
		{"app, a wrong code", oneWayState(func(state *auth.SigninState) {
			secretDoors(state)
			state.Problem, state.Way = auth.ProblemCode, auth.WayAuthenticator
			state.Address = "ada@example.com"
		})},
		{"id, paused", oneWayState(func(state *auth.SigninState) {
			idStar(state)
			secretDoors(state)
			state.Problem, state.Way = auth.ProblemPaused, auth.WayPassphrase
		})},
	}
}

func secretDoors(state *auth.SigninState) {
	state.Authenticator = &auth.SecretDoor{Path: "/signin/code"}
	state.Passphrase = &auth.SecretDoor{Path: "/signin/passphrase"}
}

var anchors = regexp.MustCompile(`(?s)<a\b([^>]*)>(.*?)</a>`)

// The checks every state of the classic screen passes, held for every
// one-way state too: one heading, focus where Focus says, no
// role="alert", named controls, unique ids, and every hook styled.
func TestOneWayStatesKeepTheScreensRules(t *testing.T) {
	css := string(everyFiestaRule())
	ids := regexp.MustCompile(`\sid="([^"]*)"`)
	for _, state := range oneWayStates() {
		out := render(t, "signin", signinData(state.st))
		if got := len(h1Pattern.FindAllString(out, -1)); got != 1 {
			t.Errorf("%s: %d headings", state.name, got)
		}
		focus := autofocusPattern.FindAllString(out, -1)
		if want := state.st.Focus(); len(focus) != min(1, len(want)) {
			t.Errorf("%s: %d autofocus, Focus says %q", state.name,
				len(focus), want)
		}
		if strings.Contains(out, `role="alert"`) {
			t.Errorf("%s renders role=alert", state.name)
		}
		for _, link := range anchors.FindAllStringSubmatch(out, -1) {
			if text(link[2]) == "" {
				t.Errorf("%s: a link with no text: %s", state.name, link[0])
			}
		}
		seen := map[string]bool{}
		for _, id := range ids.FindAllStringSubmatch(out, -1) {
			if seen[id[1]] {
				t.Errorf("%s: id %q twice", state.name, id[1])
			}
			seen[id[1]] = true
		}
		for name := range rstVocabulary(out) {
			if name != "rst-tone~=info" && !qualifiedOnly[name] &&
				!tokensStyle(css, name) {
				t.Errorf("%s: tokens.css has no selector for %q",
					state.name, name)
			}
		}
		if strings.Contains(out, "rastrillo.ui.") {
			t.Errorf("%s: an unresolved key:\n%s", state.name, out)
		}
	}
}

// One way in per screen: the door's one primary, then a quiet way on.
func TestOneWayDrawsOnePrimary(t *testing.T) {
	primary := regexp.MustCompile(`rst-btn="primary block"`)
	for _, state := range oneWayStates() {
		out := render(t, "signin", signinData(state.st))
		want := 1
		switch state.st.Door() {
		case "ways", "sent":
			want = 0
		}
		if got := len(primary.FindAllString(out, -1)); got != want {
			t.Errorf("%s (door %s): %d primaries, want %d", state.name,
				state.st.Door(), got, want)
		}
		if strings.Contains(out, "rst-signin-or") {
			t.Errorf("%s: an \"or\" between two ways on one screen",
				state.name)
		}
	}
}

// Other ways to sign in is on every door with another way; an email-only
// app shows Use a different email in its place.
func TestOtherWaysOrADifferentEmail(t *testing.T) {
	other := html.EscapeString(defaultT("rastrillo.ui.signin_ways"))
	different := html.EscapeString(defaultT("rastrillo.ui.signin_different"))
	for _, state := range oneWayStates() {
		out := render(t, "signin", signinData(state.st))
		door := state.st.Door()
		hasOther := strings.Contains(out, ">"+other+"</span>")
		wantOther := door != "ways" && door != "sent" &&
			len(state.st.Ways()) > 0
		if hasOther != wantOther {
			t.Errorf("%s: Other ways shown %v, want %v", state.name,
				hasOther, wantOther)
		}
		forgets := len(forgetForm.FindAllString(out, -1))
		wantForget := 0
		switch {
		case door == "sent", door == "ways" && state.st.Remembered != nil:
			wantForget = 1
		case !wantOther && (door == "keymail" || door == "link"):
			wantForget = 1
		}
		if forgets != wantForget {
			t.Errorf("%s: %d forget forms, want %d", state.name, forgets,
				wantForget)
		}
		if wantForget == 1 && (!strings.Contains(out, different) ||
			!strings.Contains(out, `name="way" value="email"`)) {
			t.Errorf("%s: the forget form does not open the email way:\n%s",
				state.name, out)
		}
	}
}

// Every link off the screen keeps where the visitor was going.
func TestOneWayLinksCarryReturnTo(t *testing.T) {
	checked := 0
	defer func() {
		// Every door but Sent links on, so a screen with no links at all
		// would pass the loop with nothing checked.
		if checked < len(oneWayStates()) {
			t.Errorf("%d links checked across %d states", checked,
				len(oneWayStates()))
		}
	}()
	for _, state := range oneWayStates() {
		st := state.st
		st.ReturnTo = "/docs/7?tab=a"
		out := render(t, "signin", signinData(st))
		for _, link := range anchors.FindAllStringSubmatch(out, -1) {
			href := regexp.MustCompile(`href="([^"]*)"`).
				FindStringSubmatch(link[1])
			if href == nil {
				continue
			}
			checked++
			parsed, err := url.Parse(html.UnescapeString(href[1]))
			if err != nil ||
				parsed.Query().Get("return_to") != "/docs/7?tab=a" {
				t.Errorf("%s: %s drops return_to", state.name, href[1])
			}
		}
	}
}

func TestTheChooserListsTheOtherWays(t *testing.T) {
	byName := oneWayByName()
	out := render(t, "signin", signinData(byName["app, the chooser"]))
	for _, want := range []string{
		`<h1 id="rst-signin-heading">` +
			html.EscapeString(defaultT("rastrillo.ui.signin_ways")),
		`href="/signin?way=email"`,
		`<bdi>ada@example.com</bdi>`,
		html.EscapeString(defaultT("rastrillo.ui.signin_back")),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the chooser lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, `href="/signin?way=oficina"`) {
		// The chooser was opened from the remembered Oficina ID door,
		// so it does not offer that door again.
		t.Errorf("the chooser offers the way it was opened from:\n%s", out)
	}
	title := text(render(t, "signin-title",
		signinData(byName["app, the chooser"])))
	if want := defaultTf("rastrillo.ui.signin_ways_title", "name",
		"Harbour"); title != want {
		t.Errorf("the chooser's title is %q, want %q", title, want)
	}
}

func oneWayByName() map[string]auth.SigninState {
	byName := map[string]auth.SigninState{}
	for _, state := range oneWayStates() {
		byName[state.name] = state.st
	}
	return byName
}

func TestTheFederatedDoorIsALinkWithItsGlyph(t *testing.T) {
	st := oneWayByName()["app, Oficina ID"]
	st.ReturnTo = "/docs/7"
	out := render(t, "signin", signinData(st))
	want := `<a rst-btn="primary block" ` +
		`href="/signin/oficina?return_to=%2Fdocs%2F7" autofocus>` +
		oficinaGlyph + `<span>` + html.EscapeString(defaultTf(
		"rastrillo.ui.signin_federated", "name", "Oficina ID")) +
		`</span></a>`
	if !strings.Contains(out, want) {
		t.Errorf("the federated door is not %s:\n%s", want, out)
	}
	// Never captioned with an address, though one is remembered.
	if strings.Contains(out, "ada@example.com") {
		t.Errorf("the federated door shows an address:\n%s", out)
	}
}

// No pop-in: the passkey door ships hidden, as on the classic screen,
// and signin-head's probe shows it before the first paint (#433). It
// falls back to the email way, and a browser with no script gets a
// line instead.
func TestTheOneWayPasskeyDoorWaitsForTheProbe(t *testing.T) {
	out := render(t, "signin", signinData(oneWayByName()["id, a passkey"]))
	button := regexp.MustCompile(`<button[^>]*data-rst-passkey[^>]*>`).
		FindString(out)
	for _, want := range []string{
		" hidden ", `data-rst-passkey-fallback="/signin?way=email"`,
		`data-rst-passkey-unavailable="`,
	} {
		if !strings.Contains(button, want) {
			t.Errorf("the passkey button lacks %s: %s", want, button)
		}
	}
	if strings.Contains(button, "disabled") {
		t.Errorf("the one-way passkey door is disabled: %s", button)
	}
	head := render(t, "signin-head",
		signinData(oneWayByName()["id, a passkey"]))
	if head != `<script src="/static/passkey-probe.js"></script>`+"\n" {
		t.Errorf("signin-head is %q, want the probe", head)
	}
	if !strings.Contains(out, "<noscript><p>"+html.EscapeString(
		defaultT("rastrillo.ui.signin_passkey_noscript"))) {
		t.Errorf("no <noscript> line:\n%s", out)
	}
	data := signinData(oneWayByName()["id, a passkey"])
	data["Preview"] = true
	preview := render(t, "signin", data)
	shown := regexp.MustCompile(
		`<div rst-signin-passkey="before"><button[^>]*>`).
		FindString(preview)
	if shown == "" || strings.Contains(shown, "hidden") ||
		strings.Contains(preview, "<script") {
		t.Errorf("a Preview hides the door or loads a script:\n%s",
			preview)
	}
}

func TestTheFieldOffersPasskeysInItsAutofill(t *testing.T) {
	out := render(t, "signin", signinData(oneWayByName()["id, nothing"]))
	for _, want := range []string{
		`autocomplete="username webauthn"`,
		`data-rst-passkey-conditional`,
		`<script type="module" src="/static/passkey-signin.mjs"></script>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the id.* field lacks %s:\n%s", want, out)
		}
	}
	app := render(t, "signin",
		signinData(oneWayByName()["app, email chosen"]))
	if strings.Contains(app, "webauthn") || strings.Contains(app, "<script") {
		t.Errorf("a field with no passkey door offers passkeys:\n%s", app)
	}
}

// An app's own problem is the page's problem, escaped, in both modes.
func TestAnAppProblemIsShownAndEscaped(t *testing.T) {
	problem := &auth.AppProblem{Text: `<b>ada</b> can't use Docs.`,
		Ask: true}
	classic := auth.SigninState{Step: auth.StepReturning,
		Remembered: remembered("magiclink", "ada@example.com"),
		AppProblem: problem}
	for name, st := range map[string]auth.SigninState{
		"one-way": oneWayState(func(st *auth.SigninState) {
			st.Remembered = classic.Remembered
			st.AppProblem = problem
		}),
		"classic": classic,
	} {
		out := render(t, "signin", signinData(st))
		if !strings.Contains(out, `id="rst-signin-app-problem"`) ||
			!strings.Contains(out, "&lt;b&gt;ada&lt;/b&gt;") ||
			!strings.Contains(out, `id="rst-signin-email"`) {
			t.Errorf("%s: the problem or the field is missing:\n%s",
				name, out)
		}
		if title := text(render(t, "signin-title", signinData(st))); title !=
			defaultTf("rastrillo.ui.signin_problem_title", "name",
				"Harbour") {
			t.Errorf("%s: title %q", name, title)
		}
	}
}

// A step-up behind an error posts reauth=1 with the field, so Begin's
// problem redirect can keep it.
func TestAStepUpFormPostsReauth(t *testing.T) {
	st := oneWayState(func(st *auth.SigninState) {
		st.Problem, st.Reauth = auth.ProblemRate, true
	})
	out := render(t, "signin", signinData(st))
	form := beginForm.FindString(out)
	reauth := `<input type="hidden" name="reauth" value="1">`
	if !strings.Contains(form, reauth) {
		t.Errorf("the step-up's field does not post reauth:\n%s", out)
	}
	plain := render(t, "signin", signinData(oneWayState(
		func(st *auth.SigninState) { st.Problem = auth.ProblemRate })))
	if strings.Contains(plain, `name="reauth"`) {
		t.Errorf("an ordinary sign-in posts reauth:\n%s", plain)
	}
}

// Fiesta styles the one-way door by its own hooks: the door's
// one-way token, the chooser's box of rows, and the small controls'
// chevron, the Sent screen's Use a different email included.
func TestTheOneWayDoorCarriesFiestasHooks(t *testing.T) {
	byName := oneWayByName()
	door := render(t, "signin", signinData(byName["app, a link"]))
	if !strings.Contains(door, `<div rst-signin-door="one-way">`) {
		t.Errorf("the one-way door lacks its token:\n%s", door)
	}
	chooser := render(t, "signin", signinData(byName["app, the chooser"]))
	rows := regexp.MustCompile(`(?s)<div rst-signin-ways>\n(.*?)</div>`).
		FindStringSubmatch(chooser)
	if rows == nil || !strings.Contains(rows[1], `href="/signin?way=email"`) ||
		!strings.Contains(rows[1], `action="/signin/forget"`) ||
		strings.Contains(rows[1], defaultT("rastrillo.ui.signin_back")) {
		t.Errorf("the chooser's rows and only they sit in rst-signin-ways:\n%s",
			chooser)
	}
	sent := render(t, "signin", signinData(byName["app, sent"]))
	button := regexp.MustCompile(`(?s)<button rst-btn="ghost"[^>]*>(.*?)` +
		`</button>`).FindStringSubmatch(sent)
	if button == nil || !strings.Contains(button[1], `d="m9 18 6-6-6-6"`) {
		t.Errorf("Sent's Use a different email has no chevron:\n%s", sent)
	}
}

func inputNamed(out, name string) string {
	return regexp.MustCompile(`<input[^>]*\sname="` + name + `"[^>]*>`).
		FindString(out)
}

// The two secret doors are one form each: the address, prefilled, the
// code or passphrase in the field a password manager or a phone's
// keyboard expects, posted to the door's Path with where the visitor
// was going and the step-up. Each offers a link instead and the
// chooser.
func TestSecretDoorsRender(t *testing.T) {
	byName := oneWayByName()
	for name, want := range map[string]struct {
		action, field string
		attrs         []string
	}{
		"app, an authenticator": {"/signin/code", "code", []string{
			`inputmode="numeric"`, `autocomplete="one-time-code"`,
			`required`}},
		"app, a passphrase": {"/signin/passphrase", "passphrase",
			[]string{`type="password"`, `autocomplete="current-password"`,
				`required`}},
	} {
		state := byName[name]
		state.ReturnTo, state.Reauth = "/docs/7", true
		out := render(t, "signin", signinData(state))
		form := regexp.MustCompile(`(?s)<form rst-signin-form ` +
			`method="post" action="` + want.action + `"[^>]*>.*?</form>`).
			FindString(out)
		if form == "" {
			t.Fatalf("%s: no form posting to %s:\n%s", name, want.action,
				out)
		}
		for _, hidden := range []string{
			`<input type="hidden" name="return_to" value="/docs/7">`,
			`<input type="hidden" name="reauth" value="1">`,
		} {
			if !strings.Contains(form, hidden) {
				t.Errorf("%s: the form lacks %s:\n%s", name, hidden, form)
			}
		}
		address := inputNamed(form, "address")
		for _, attr := range []string{`type="email"`,
			`value="ada@example.com"`, `autocomplete="username"`} {
			if !strings.Contains(address, attr) {
				t.Errorf("%s: the address field lacks %s: %s", name, attr,
					address)
			}
		}
		secret := inputNamed(form, want.field)
		for _, attr := range want.attrs {
			if !strings.Contains(secret, attr) {
				t.Errorf("%s: the secret field lacks %s: %s", name, attr,
					secret)
			}
		}
		instead := `<a rst-btn="ghost" href="` +
			html.EscapeString(state.EmailHref()) + `"><span>` +
			html.EscapeString(defaultT("rastrillo.ui.signin_email_instead"))
		if !strings.Contains(out, instead) {
			t.Errorf("%s: no %s:\n%s", name, instead, out)
		}
		other := `href="` + html.EscapeString(state.WaysHref()) + `"><span>` +
			html.EscapeString(defaultT("rastrillo.ui.signin_ways"))
		if !strings.Contains(out, other) {
			t.Errorf("%s: no %s:\n%s", name, other, out)
		}
	}
}

// A secret door's form carries the page's proof of work as the email
// form does, and the page loads the proof script once.
func TestSecretDoorsCarryTheProof(t *testing.T) {
	guard := proofGuard(t, 12)
	for _, name := range []string{"app, an authenticator",
		"app, a passphrase", "app, a wrong code"} {
		state := oneWayByName()[name]
		form := guard.Form(time.Unix(1_800_000_000, 0), auth.ProofScope)
		state.Proof = &form
		out := render(t, "signin", signinData(state))
		door := regexp.MustCompile(`(?s)<form rst-signin-form ` +
			`method="post" action="/signin/(?:code|passphrase)"[^>]*>` +
			`.*?</form>`).FindString(out)
		for _, want := range []string{"data-pow-form", `name="pow_`,
			"disabled data-pow-submit", "<noscript>"} {
			if !strings.Contains(door, want) {
				t.Errorf("%s: the form lacks %s:\n%s", name, want, door)
			}
		}
		if got := strings.Count(out, `src="/pow/pow.js"`); got != 1 {
			t.Errorf("%s: the proof script %d times:\n%s", name, got, out)
		}
	}
}
