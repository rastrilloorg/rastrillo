package main

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
)

func TestASignedOutVisitorIsSentToSignIn(t *testing.T) {
	visitor := start(t).browser()
	visitor.get("/notes?x=1").wants(http.StatusSeeOther).
		wantsHeader("Location", "/signin?return_to=%2Fnotes%3Fx%3D1")
	for _, path := range []string{
		"/notes", "/notes/1", "/notes/abc", "/notes/1/delete",
	} {
		visitor.send(http.MethodPost, path, "title=%zz").
			wants(http.StatusForbidden).wantsHeader("Location", "")
	}
}

func TestOnlyGETAndHEADAreSentToSignIn(t *testing.T) {
	visitor := start(t).browser()
	for path, signin := range map[string]string{
		"/notes?x=1": "/signin?return_to=%2Fnotes%3Fx%3D1",
		"/account":   "/signin?return_to=%2Faccount",
	} {
		visitor.send(http.MethodHead, path, "").wants(http.StatusSeeOther).
			wantsHeader("Location", signin)
		// SESS-6 leaves a method with no handler open: a guard in a group
		// runs only for the group's own routes.
		visitor.send(http.MethodOptions, path, "").
			wants(http.StatusMethodNotAllowed)
		visitor.send(http.MethodPut, path, "").
			wants(http.StatusMethodNotAllowed)
	}
	// SESS-9 on its own: signed in, with a proof that is too old.
	visitor.post("/probe/sign-in",
		url.Values{"subject": {"ann"}, "auth_age": {"905"}}).
		wants(http.StatusSeeOther)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		visitor.send(method, "/account", "").wants(http.StatusSeeOther).
			wantsHeader("Location", "/signin?return_to=%2Faccount&reauth=1")
	}
}

func TestAnOldProofIsAskedForAgain(t *testing.T) {
	probe := start(t)
	for age, status := range map[string]int{
		"0": http.StatusOK, "890": http.StatusOK,
		"905": http.StatusSeeOther,
	} {
		visitor := probe.browser()
		visitor.post("/probe/sign-in",
			url.Values{"subject": {"ann"}, "auth_age": {age}}).
			wants(http.StatusSeeOther)
		page := visitor.get("/account").wants(status)
		if status == http.StatusSeeOther {
			page.wantsHeader("Location",
				"/signin?return_to=%2Faccount&reauth=1")
		}
	}
}

func TestSigningInGoesOnlyToAPathOnThisSite(t *testing.T) {
	visitor := start(t).browser()
	for asked, want := range map[string]string{
		"":                "/",
		"/notes?x=1":      "/notes?x=1",
		"//evil.example":  "/",
		"/\\evil.example": "/",
		"https://evil":    "/",
	} {
		visitor.post("/probe/sign-in", url.Values{
			"subject": {"ann"}, "return_to": {asked}}).
			wants(http.StatusSeeOther).wantsHeader("Location", want)
	}
	visitor.post("/probe/sign-in?return_to=/notes",
		url.Values{"subject": {"ann"}}).
		wants(http.StatusSeeOther).wantsHeader("Location", "/")
}

func TestTheHomePageNamesTheSubjectAsItWasSent(t *testing.T) {
	probe := start(t)
	for _, subject := range []string{" ann <b>&amp;", "🦀"} {
		got := probe.signedIn(subject).get("/").texts("data-viewer")
		if !slices.Equal(got, []string{subject}) {
			t.Errorf("the viewer is %q, want %q", got, subject)
		}
	}
	got := probe.browser().get("/").texts("data-viewer")
	if !slices.Equal(got, []string{""}) {
		t.Errorf("the viewer is %q with nobody signed in", got)
	}
}

func TestSigningOutEndsTheSessionItself(t *testing.T) {
	probe := start(t)
	ann := probe.signedIn("ann")
	kept := ann.get("/notes").wants(http.StatusOK).Request.Header
	ann.post("/signout", nil).wants(http.StatusSeeOther).
		wantsHeader("Location", "/")
	ann.get("/notes").wants(http.StatusSeeOther)
	probe.browser().get("/notes", "Cookie", kept.Get("Cookie")).
		wants(http.StatusSeeOther)
}

func TestARequestFromAnotherSiteIsRefused(t *testing.T) {
	probe := start(t)
	ann := probe.signedIn("ann")
	for _, headers := range [][]string{
		{"Origin", "https://evil.example"},
		{"Origin", "null"},
		{"Sec-Fetch-Site", "cross-site"},
		{"Origin", ""},
	} {
		for _, path := range []string{
			"/notes", "/probe/sign-in", "/signout", "/probe/orphan",
			"/hook/inner",
		} {
			ann.send(http.MethodPost, path, "title=Milk", headers...).
				wants(http.StatusForbidden)
		}
		ann.send(http.MethodPost, "/hook", "", headers...).
			wants(http.StatusNoContent)
	}
	ann.post("/hook/inner", nil).wants(http.StatusNoContent)
	ann.get("/notes").wants(http.StatusOK)
	if probe.count("SELECT count(*) FROM notes") != 0 {
		t.Error("a refused request made a note")
	}
}
