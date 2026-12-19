package ui

import (
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/signin"
)

const emailHelp = "Anyone can sign in with <any> address."

// helpLine is the line as the email field draws it, and helpWired the
// attribute that makes a screen reader say it with the field.
const (
	helpLine = `<p rst-field-help id="rst-signin-email-help">` +
		`Anyone can sign in with &lt;any&gt; address.</p>`
	helpWired = `aria-describedby="rst-signin-email-help"`
)

// helpShown says whether the card draws the help under the email field,
// as a sighted reader and a screen reader each get it, and fails if the
// two disagree.
func helpShown(t *testing.T, name, out string) bool {
	t.Helper()
	line := strings.Contains(out, helpLine)
	if wired := strings.Contains(emailField(out), helpWired); wired != line {
		t.Errorf("%s: help drawn %v but wired to the field %v",
			name, line, wired)
	}
	return line
}

// emailField is the email input's own tag, or "".
func emailField(out string) string {
	return regexp.MustCompile(`<input [^>]*id="rst-signin-email"[^>]*>`).
		FindString(out)
}

// helpCase is one card and whether EmailHelp shows on it.
type helpCase struct {
	name string
	st   auth.SigninState
	want bool
}

// helpCases is every state of both screens. The states that show the
// line are named, so a card that lost its email field can't pass.
func helpCases() []helpCase {
	shown := map[string]bool{
		"ask": true, "ask with a passkey door": true,
		"returning passkey": true, "returning passkey, no door": true,
		"rate": true, "expired": true, "generic": true,
		"reauth, ask": true,
	}
	var cases []helpCase
	for _, state := range signinStates() {
		cases = append(cases,
			helpCase{state.name, state.st, shown[state.name]})
	}
	for _, state := range oneWayStates() {
		cases = append(cases, helpCase{
			"one-way " + state.name, state.st, oneWayShown[state.name]})
	}
	return cases
}

// An app that treats some addresses differently says so where the card
// asks for one to begin with. Anywhere else the card is unchanged.
func TestEmailHelpShowsWhereTheCardAsksWhoYouAre(t *testing.T) {
	for _, card := range helpCases() {
		data := signinData(card.st)
		before := render(t, "signin", data)
		if strings.Contains(before, "rst-field-help") {
			t.Errorf("%s: a help line with no EmailHelp", card.name)
		}
		data["EmailHelp"] = emailHelp
		out := render(t, "signin", data)
		if got := helpShown(t, card.name, out); got != card.want {
			t.Errorf("%s: help drawn %v, want %v", card.name, got, card.want)
		}
		if !card.want && out != before {
			t.Errorf("%s: help changed a card that does not draw it",
				card.name)
		}
	}
}

// After a Keymail failure the form always sends a link, and Force
// carries that on once the failure itself is gone from the page. Either
// one alone leaves the line out.
func TestEmailHelpIsDroppedWhenTheFormForcesALink(t *testing.T) {
	for _, st := range []auth.SigninState{
		{Step: auth.StepAsk, Force: true},
		{Step: auth.StepAsk, OneWay: true, Force: true},
		{Step: auth.StepAsk, Problem: auth.ProblemKeymail},
		{Step: auth.StepAsk, OneWay: true, Problem: auth.ProblemKeymail},
	} {
		data := signinData(st)
		data["EmailHelp"] = emailHelp
		out := render(t, "signin", data)
		if helpShown(t, "forced", out) || emailField(out) == "" {
			t.Errorf("one-way %v, problem %q: help beside a form that "+
				"always sends a link:\n%s", st.OneWay, st.Problem, out)
		}
	}
}

func TestSigninViewPassesEmailHelpOn(t *testing.T) {
	st := signinData(auth.SigninState{Step: auth.StepAsk})["State"]
	state := st.(auth.SigninState)
	data := viewData(signin.View{Signin: &state})
	data["EmailHelp"] = emailHelp
	if out := render(t, "signin-view", data); !strings.Contains(out, helpLine) {
		t.Errorf("signin-view drops EmailHelp:\n%s", out)
	}
}

// oneWayShown names the one-way states that start from an address. The
// secret doors ask for one too, but to go with a code or a passphrase.
var oneWayShown = map[string]bool{
	"app, email chosen": true, "app, refused": true,
	"app, rate": true, "id, nothing": true,
}
