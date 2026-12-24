package signin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A person who leaves while their passphrase waits to be hashed made no
// guess, so it must not count toward a pause.
func TestAPassphraseThatWasNeverCheckedIsNotAMiss(t *testing.T) {
	test := newRig(t, nil)
	ctx, leave := context.WithCancel(t.Context())
	test.signins.checkPassphrase = func(
		ctx context.Context, _, _, _ string,
	) (bool, error) {
		leave()
		return false, ctx.Err()
	}
	form := url.Values{"address": {ada}, "passphrase": {adaSecret}}
	request := httptest.NewRequestWithContext(ctx, http.MethodPost,
		testOrigin+PassphrasePath, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	test.signins.SignInWithPassphrase(httptest.NewRecorder(), request)
	if misses := test.misses(); misses != 0 {
		t.Errorf("%d misses are counted for a passphrase nobody checked, "+
			"want 0", misses)
	}
}
