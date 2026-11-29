// Package handofftest plays the root app in tests, so an instance's tests
// never hand-sign a token themselves.
package handofftest

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/assertion"
	"amadan.net/rastrillo/rastrillo/crypto"
	"amadan.net/rastrillo/rastrillo/granttoken"
	"amadan.net/rastrillo/rastrillo/instance"
	"amadan.net/rastrillo/rastrillo/rootcall"
	"amadan.net/rastrillo/rastrillo/roster"
)

const lifetime = 60 * time.Second

// Root is a fake root app with one signing key.
type Root struct {
	Origin string
	Key    *crypto.Keypair
	KeyID  string

	// Now is the root's clock. Nil means time.Now. Set it to the clock
	// the instance under test uses, or its checks will see tokens from
	// another time.
	Now func() time.Time
}

// New makes a root at https://root.test with a fresh key.
func New(t testing.TB) *Root {
	t.Helper()
	key, err := crypto.Generate()
	if err != nil {
		t.Fatalf("handofftest: key: %v", err)
	}
	return &Root{Origin: "https://root.test", Key: key, KeyID: "k1"}
}

func (root *Root) now() time.Time {
	if root.Now == nil {
		return time.Now()
	}
	return root.Now()
}

// Setup is what an instance under this root is started with.
func (root *Root) Setup() instance.Setup {
	return instance.Setup{
		Mode: instance.Rooted,
		Root: root.Origin,
		Keys: map[string][]byte{root.KeyID: root.Key.SignPub()},
	}
}

// Assert answers the instance's Enter redirect the way the root would for
// a signed-in subject. It returns the form to POST back to the instance.
// The subject signed in at the root just now, so any max_age is met.
func (root *Root) Assert(
	t testing.TB, enter *http.Response, subject string,
) url.Values {
	t.Helper()
	return root.AssertAt(t, enter, subject, root.now())
}

// AssertAt is Assert for a subject who signed in at the root at authTime.
// The assertion's auth_time is authTime. It ignores max_age, as a root
// that does not honour it would, so a test can check that the instance
// still treats the older sign-in as old. authTime must not be after Now.
func (root *Root) AssertAt(
	t testing.TB, enter *http.Response, subject string, authTime time.Time,
) url.Values {
	t.Helper()
	location, err := enter.Location()
	if err != nil {
		t.Fatalf("handofftest: enter redirect: %v", err)
	}
	query := location.Query()
	id, err := assertion.RandomID()
	if err != nil {
		t.Fatalf("handofftest: assertion id: %v", err)
	}
	now := root.now().Unix()
	token, err := assertion.Sign(root.Key, assertion.Claims{
		Version:   1,
		Issuer:    root.Origin,
		Audience:  query.Get("aud"),
		Subject:   subject,
		KeyID:     root.KeyID,
		ID:        id,
		Nonce:     query.Get("nonce"),
		IssuedAt:  now,
		ExpiresAt: now + int64(lifetime/time.Second),
		AuthTime:  authTime.Unix(),
	})
	if err != nil {
		t.Fatalf("handofftest: sign assertion: %v", err)
	}
	return url.Values{"assertion": {token}}
}

// Roster signs a snapshot for one instance, ready to POST to roster.Path.
func (root *Root) Roster(
	t testing.TB, audience string, sequence int64,
	state roster.State, members ...roster.Member,
) string {
	t.Helper()
	return root.RosterOrigin(t, audience, sequence, state, "", members...)
}

// RosterOrigin is Roster with the account's custom origin, which the
// instance serves on once it applies the snapshot. The audience stays
// the instance's platform host.
func (root *Root) RosterOrigin(
	t testing.TB, audience string, sequence int64,
	state roster.State, origin string, members ...roster.Member,
) string {
	t.Helper()
	return root.signRoster(t, roster.Snapshot{
		Audience: audience, Sequence: sequence, State: state,
		Members: members, Origin: origin,
	})
}

// RosterPlan is Roster with the account's plan, when it last stopped
// holding a paid plan, and when the plan stops granting. A zero lapsedAt
// means the account never lapsed or holds a paid plan again; a zero until
// means the plan has no deadline.
func (root *Root) RosterPlan(
	t testing.TB, audience string, sequence int64, state roster.State,
	plan string, lapsedAt, until time.Time, members ...roster.Member,
) string {
	t.Helper()
	snapshot := roster.Snapshot{
		Audience: audience, Sequence: sequence, State: state,
		Members: members, Plan: plan,
	}
	if !lapsedAt.IsZero() {
		snapshot.LapsedAt = lapsedAt.Unix()
	}
	if !until.IsZero() {
		snapshot.PlanUntil = until.Unix()
	}
	return root.signRoster(t, snapshot)
}

// signRoster fills in what this root says of every snapshot it signs.
func (root *Root) signRoster(
	t testing.TB, snapshot roster.Snapshot,
) string {
	t.Helper()
	now := root.now().Unix()
	snapshot.Version = 1
	snapshot.Issuer = root.Origin
	snapshot.KeyID = root.KeyID
	snapshot.IssuedAt = now
	snapshot.ExpiresAt = now + int64(lifetime/time.Second)
	token, err := roster.Sign(root.Key, snapshot)
	if err != nil {
		t.Fatalf("handofftest: sign roster: %v", err)
	}
	return token
}

// GrantToken signs claims as this root, filling Version, Issuer, KeyID
// and IssuedAt, and ExpiresAt as an hour from now when it is zero.
func (root *Root) GrantToken(
	t testing.TB, claims granttoken.Claims,
) string {
	t.Helper()
	now := root.now()
	claims.Version = 1
	claims.Issuer = root.Origin
	claims.KeyID = root.KeyID
	claims.IssuedAt = now.Unix()
	if claims.ExpiresAt == 0 {
		claims.ExpiresAt = now.Add(time.Hour).Unix()
	}
	token, err := granttoken.Sign(root.Key, claims)
	if err != nil {
		t.Fatalf("handofftest: sign grant token: %v", err)
	}
	return token
}

// Call signs a root call to target, an https:// URL on the instance's
// platform host. It returns the request as the instance's server reads
// it, ready for a handler behind rootcall's Guard. body may be nil.
func (root *Root) Call(
	t testing.TB, method, target string, body []byte,
) *http.Request {
	t.Helper()
	caller := rootcall.Caller{
		Origin: root.Origin, Key: root.Key, KeyID: root.KeyID, Now: root.now,
	}
	request, err := caller.NewRequest(
		context.Background(), method, target, body)
	if err != nil {
		t.Fatalf("handofftest: sign call: %v", err)
	}
	// Through the wire format, so RequestURI and Host are what a server
	// parses off the connection.
	var wire bytes.Buffer
	if err := request.Write(&wire); err != nil {
		t.Fatalf("handofftest: write call: %v", err)
	}
	received, err := http.ReadRequest(bufio.NewReader(&wire))
	if err != nil {
		t.Fatalf("handofftest: read call: %v", err)
	}
	return received
}
