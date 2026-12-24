package vault

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/crypto"
	"amadan.net/rastrillo/rastrillo/internal/lookagain"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// The handoff moves one credential between an instance and a home
// through the person's browser: secrets ride URL fragments (which
// never reach a server) on the way out, and come back sealed to an
// ephemeral key minted for exactly one return. The instance and the
// home never speak — Eleven's model, kept deliberately.

// restoreContext is the crypto.Seal context for the restore return
// leg. Pinned: changing it strands every home already sealing under it.
const restoreContext = "rastrillo/vault/restore/v1"

// RestoreRequest is what a client carries TO the home's restore page
// (as a URL fragment): where to return, a one-time nonce, and the
// ephemeral public key the answer must be sealed to.
type RestoreRequest struct {
	V      int    `json:"v"`
	Ret    string `json:"ret"`
	Nonce  string `json:"nonce"`
	EphPub []byte `json:"eph_pub"`
}

// restoreReturn is the sealed answer's plaintext shape.
type restoreReturn struct {
	Token string `json:"token"`
	Nonce string `json:"nonce"`
}

// NewRestoreRequest mints the ephemeral keypair and nonce for one
// restore round trip. The keypair lives exactly as long as the round
// trip and is never stored server-side.
func NewRestoreRequest(ret string) (RestoreRequest, *crypto.Keypair, error) {
	kp, err := crypto.Generate()
	if err != nil {
		return RestoreRequest{}, nil, err
	}
	nonce, err := newNonce()
	if err != nil {
		return RestoreRequest{}, nil, err
	}
	return RestoreRequest{V: 1, Ret: ret, Nonce: nonce, EphPub: kp.BoxPub()}, kp, nil
}

// OpenRestoreReturn opens the home's sealed answer with the round
// trip's ephemeral keypair and verifies the nonce — a stale or
// replayed return fails closed.
func OpenRestoreReturn(kp *crypto.Keypair, nonce string, sealed []byte) (token string, err error) {
	plain, err := crypto.Open(kp, restoreContext, sealed)
	if err != nil {
		return "", err
	}
	var rr restoreReturn
	if err := json.Unmarshal(plain, &rr); err != nil {
		return "", err
	}
	if rr.Nonce != nonce || rr.Token == "" {
		return "", errNonce
	}
	return rr.Token, nil
}

// EnrolAnswer is the enrol handler's JSON response: the home URL the
// browser navigates to (payload already in the fragment) plus the
// payload's own fields for clients that assemble their own URL.
type EnrolAnswer struct {
	EnrolURL string     `json:"enrol_url"`
	Nonce    string     `json:"nonce"`
	Entry    EnrolEntry `json:"entry"`
}

// EnrolEntry is what the home stores in the person's servers blob:
// this instance's origin and the session token, a copy of the enrolling
// session, that will re-admit them here.
type EnrolEntry struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// Handoff is the instance's two handlers for the vault handoff. Mount
// Enrol behind sessions.RequireFresh and Restore on the signed-out
// router; both under the app-wide csrf middleware like every other POST.
type Handoff struct {
	// Sessions is the app's session store — Enrol mints through it,
	// Restore adopts through it.
	Sessions *sessions.Sessions

	// Home is the home service's origin, scheme included. An app with
	// no home never constructs a Handoff.
	Home string

	// Origin is this app's own external origin — what the home's
	// entry for this instance points back at.
	Origin string

	// SigninPath is where a failed restore lands. Default "/signin".
	SigninPath string

	// EnrolWithin is how recently the session must have been proved
	// for Enrol to mint a token. Default 10 minutes.
	EnrolWithin time.Duration
}

// pathRouted answers 404 under a base path or on its direct host, and
// logs it, to the default logger because Handoff has none. Every tenant
// on a shared origin would set the same root __Host- session cookie, so
// a restore here would sign the reader out of the hub and every other
// tenant, and an enrolled token would name the bare origin they all
// share (spec §6.3: tenants verify, never mint; see
// sessions.ErrPathRouted). A tenant signs people in through its hub.
func pathRouted(w http.ResponseWriter, r *http.Request) bool {
	if !basepath.PathRouted(r) {
		return false
	}
	slog.Error("rastrillo/vault: sign-in refused under a base path; sign in at the hub", "path", basepath.Path(r, r.URL.Path))
	http.NotFound(w, r)
	return true
}

// Enrol answers the payload a signed-in browser carries to the home's
// enrol page: a session token for this instance — never the browser's
// own cookie — plus the origin the entry names. The token is a copy of
// the browser's session (sessions.MintFor): the same method and proof
// time, so it opens nothing the session could not, and it ends when the
// session expires or is revoked. POST only; mount behind
// sessions.RequireFresh.
func (h Handoff) Enrol(w http.ResponseWriter, r *http.Request) {
	if pathRouted(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	sess, ok := h.enrolling(w, r)
	if !ok {
		return
	}
	token, err := h.Sessions.MintFor(r, sessions.Session{
		Subject: sess.Subject, Method: sess.Method, AuthTime: sess.AuthTime})
	if err != nil {
		http.Error(w, "could not mint", http.StatusInternalServerError)
		return
	}
	nonce, err := newNonce()
	if err != nil {
		http.Error(w, "could not mint", http.StatusInternalServerError)
		return
	}
	answer := EnrolAnswer{Nonce: nonce, Entry: EnrolEntry{URL: h.Origin, Token: token}}
	payload, err := json.Marshal(struct {
		V     int        `json:"v"`
		Nonce string     `json:"nonce"`
		Ret   string     `json:"ret"`
		Entry EnrolEntry `json:"entry"`
	}{1, nonce, h.Origin, answer.Entry})
	if err != nil {
		http.Error(w, "could not mint", http.StatusInternalServerError)
		return
	}
	answer.EnrolURL = h.Home + "/enrol#" + base64.RawURLEncoding.EncodeToString(payload)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(answer)
}

// Restore adopts the token the browser unwrapped from the home's
// return fragment: a live row gains this browser's cookie and the
// request redirects to its same-site return_to; a dead token lands on
// the signin page with no cookie — restore failure is a signin
// prompt, never an error page. POST only, signed-out.
func (h Handoff) Restore(w http.ResponseWriter, r *http.Request) {
	if pathRouted(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	signin := h.SigninPath
	if signin == "" {
		signin = "/signin"
	}
	// The token signs the person in, whatever session they had.
	lookagain.Quiet(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreBytes)
	token := r.PostFormValue("token")
	if token == "" {
		http.Redirect(w, r, signin, http.StatusSeeOther)
		return
	}
	if _, ok := h.Sessions.Adopt(w, r, token); !ok {
		http.Redirect(w, r, signin, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, sessions.SafeReturn(r, "/"), http.StatusSeeOther)
}

// errNonce is OpenRestoreReturn's refusal — wrapped once so tests and
// callers need no string match.
var errNonce = errNonceType{}

type errNonceType struct{}

func (errNonceType) Error() string {
	return "rastrillo/vault: restore return failed its nonce or carried no token"
}

// newNonce mints a 16-byte base64url one-time value.
func newNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
