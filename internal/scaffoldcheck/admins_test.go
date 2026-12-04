package scaffoldcheck

// adminsTest is written into the app's _test package once the recipe is
// followed and api.go is as the scaffold wrote it. A visitor who has
// not signed in, and a signed-in person who is not an admin, can
// neither list, create, change nor delete a resource with no scope;
// an admin can. Before, the recipe mounted the screens in the page
// group alone and the default policy let anyone with no credential
// write them, so a request with only an Origin header could rewrite a
// price.
const adminsTest = `package recipeapp_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestOnlyAnAdminUsesAResourceWithNoScope(t *testing.T) {
	t.Setenv("RECIPEAPP_ADMINS", "ada@example.com")
	handler, box := newAppWithMail(t)
	as := func(cookie *http.Cookie, method, target string,
		form url.Values) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, target,
			strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type",
			"application/x-www-form-urlencoded")
		request.Header.Set("Origin", testOrigin)
		if cookie != nil {
			request.AddCookie(cookie)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	ticket := func(name, price string) url.Values {
		return url.Values{"Name": {name}, "Price": {price},
			"Price.locale": {"root"}, "Price.currency": {"USD"}}
	}
	const list = "/admin/ticket_types"
	ada := signIn(t, handler, box, "ada@example.com")
	created := as(ada, "POST", list, ticket("VIP", "1.00"))
	row := created.Header().Get("Location")
	if created.Code != http.StatusSeeOther ||
		!strings.HasPrefix(row, list+"/") {
		t.Fatalf("an admin's create: %d %q, want 303 to the row",
			created.Code, row)
	}
	callers := map[string]*http.Cookie{
		"a visitor who has not signed in": nil,
		"a person who is not an admin": signIn(t, handler, box,
			"bob@example.com"),
	}
	for who, cookie := range callers {
		// The session guard sends a visitor to sign in before the
		// policy; a person who is not an admin gets the policy's 403.
		want := http.StatusForbidden
		if cookie == nil {
			want = http.StatusSeeOther
		}
		if answer := as(cookie, "GET", list, nil); answer.Code != want ||
			strings.Contains(answer.Body.String(), "VIP") {
			t.Errorf("%s listing: %d, want %d", who, answer.Code, want)
		}
		// Every write is a 403: the guard's to a visitor, the policy's
		// to a person who is not an admin.
		for target, form := range map[string]url.Values{
			list:                 ticket("Sneaky", "2.00"),
			row + "/edit-basics": ticket("Cheap", "0.01"),
			row + "/delete":      {},
		} {
			answer := as(cookie, "POST", target, form)
			if answer.Code != http.StatusForbidden {
				t.Errorf("%s POST %s: %d, want 403", who, target,
					answer.Code)
			}
		}
	}
	shown := as(ada, "GET", list, nil).Body.String()
	for _, written := range []string{"Sneaky", "Cheap", "0.01"} {
		if strings.Contains(shown, written) {
			t.Errorf("someone who is not an admin wrote %q:\n%s", written,
				shown)
		}
	}
	if answer := as(ada, "GET", row, nil); answer.Code != http.StatusOK ||
		!strings.Contains(answer.Body.String(), "VIP") {
		t.Errorf("someone who is not an admin deleted %s: %d", row,
			answer.Code)
	}
	// The same writes from the admin go through, so the 403s above are
	// refusals and not broken routes.
	edited := as(ada, "POST", row+"/edit-basics", ticket("VIP", "2.50"))
	deleted := as(ada, "POST", row+"/delete", url.Values{})
	if edited.Code != http.StatusSeeOther ||
		deleted.Code != http.StatusSeeOther {
		t.Errorf("the admin's edit and delete: %d and %d, want 303s",
			edited.Code, deleted.Code)
	}
}
`
