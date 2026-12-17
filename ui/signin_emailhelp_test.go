package ui

import (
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

// An app that treats some addresses differently says so on the email
// field, and nowhere else: without the field there is no address to
// choose, and after a Keymail failure the button already says it will
// send a link.
func TestEmailHelpShowsOnlyWhereTheCardAsksForAnAddress(t *testing.T) {
	for _, oneWay := range []bool{false, true} {
		for _, c := range signinStates() {
			c.st.OneWay = oneWay
			data := signinData(c.st)
			before := render(t, "signin", data)
			data["EmailHelp"] = emailHelp
			out := render(t, "signin", data)

			asks := strings.Contains(out, `id="rst-signin-email"`)
			want := asks && c.st.Problem != auth.ProblemKeymail &&
				c.st.Problem != auth.ProblemAddress
			if got := strings.Contains(out, helpLine); got != want {
				t.Errorf("one-way %v, %s: help drawn %v, want %v",
					oneWay, c.name, got, want)
			}
			if got := strings.Contains(out, helpWired); got != want {
				t.Errorf("one-way %v, %s: help wired to the field %v, "+
					"want %v", oneWay, c.name, got, want)
			}
			if !want && out != before {
				t.Errorf("one-way %v, %s: help changed a card that "+
					"does not draw it", oneWay, c.name)
			}
		}
	}
}

// Force carries on after the Keymail failure itself is gone from the
// page, and the form still always sends a link.
func TestEmailHelpIsDroppedWhenTheFormForcesALink(t *testing.T) {
	for _, oneWay := range []bool{false, true} {
		data := signinData(auth.SigninState{
			Step: auth.StepAsk, OneWay: oneWay, Force: true})
		data["EmailHelp"] = emailHelp
		if out := render(t, "signin", data); strings.Contains(out, helpWired) {
			t.Errorf("one-way %v: help beside a form that always sends "+
				"a link:\n%s", oneWay, out)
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
