package flash_test

import (
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/flash"
)

// net/http leaves a cookie with one of these characters out of the
// request, so a flash that nobody could read came back with every page.
func TestAFlashThatHoldsAForeignCharacterIsCleared(t *testing.T) {
	const saved = "bm90aWNlAFNhdmVkLg" // notice, Saved.
	for _, value := range []string{
		`"`, `\`, `"` + saved + `"`, saved + `"`, saved + "\u00e9",
		saved + "\xff", saved + "=", saved + " x", "a,b", "",
		" " + saved, "\t" + saved,
		saved + " ", saved + "\t",
	} {
		request := httptest.NewRequest("GET", "/", nil)
		request.Header.Add("Cookie", "other=1")
		request.Header.Add("Cookie",
			"theme=dark; rastrillo_flash="+value+"; last=1")
		recorder := httptest.NewRecorder()
		if shown, ok := flash.Take(recorder, request); ok {
			t.Errorf("a flash cookie %q shows %+v", value, shown)
		}
		cookies := recorder.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "rastrillo_flash" ||
			cookies[0].MaxAge >= 0 {
			t.Errorf("a flash cookie %q got %v, want it cleared",
				value, cookies)
		}
	}
}

// The name has to be the whole name, or one app's notice would clear
// another's.
func TestACookieWithALongerNameIsNoFlash(t *testing.T) {
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Cookie",
		`rastrillo_flash_acme="; x_rastrillo_flash="; rastrillo_flash`+"x=1")
	recorder := httptest.NewRecorder()
	_, ok := flash.Take(recorder, request)
	if ok || len(recorder.Result().Cookies()) != 0 {
		t.Errorf("Take = %v and set %v, want nothing",
			ok, recorder.Result().Cookies())
	}
}
