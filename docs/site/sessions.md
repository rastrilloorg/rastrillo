# 🤖 Sessions

`sessions` owns signed-in state. It does not know how a session is
earned: an identity plugin verifies a credential and calls `SignIn`, and
that call is the whole plugin contract.

Three plugins ship — [passwords](/docs/passwords),
[magic links](/docs/magic-links), and [passkeys](/docs/passkeys) as a
second factor — and you can write another without changing anything
here.

## What a session is

By default, a row in SQLite, not a signed cookie.
Sign-out and administrative
revocation are therefore real: a deleted row is dead even if the cookie
lives on. Only the SHA-256 hash of a token is stored; the token itself
exists in the cookie and nowhere else.
A hub with no database can use [signed sessions](#signed-sessions-for-a-hub) instead.

```go
writer, err := d.G.DB()
if err != nil {
	return err
}
sess, err := sessions.New(sessions.Config{
	DB:     writer,
	Origin: origin,
	Logger: logger,
})
```

`Origin` is your external origin with the scheme —
`https://app.example.com`.
It decides the `Secure` and `__Host-` cookie attributes. With session rows that is all it does: `sessions` never redirects through it.
`TTL` defaults to 30 days and `SigninPath` to `/signin`.

Build one `*Sessions` per process and share it. Its migrations go into
`BootSchema` — see [Migrations](/docs/migrations).

## CSRF

```go
r.Use(csrf.Protect(origin))
```

Mount it app-wide, above the route groups, so a route you add later is
protected without anyone remembering.

It refuses a cross-origin request with any method but `GET`, `HEAD` or
`OPTIONS`, checking `Sec-Fetch-Site` first, then `Origin`, then `Referer`. There are no
tokens to mint, nothing to thread through a template, and nothing to get
wrong in a form you wrote in a hurry.

## Guarding routes

Three of them, and the difference matters.

### Require

```go
r.Group(func(r chi.Router) {
	r.Use(sess.Require)
	r.Get("/", a.listNotes)
})
```

A signed-out `GET` or `HEAD` redirects to `SigninPath` with a same-site
`return_to`. Anything else answers 403, since a signed-out `POST` has no
sensible page to be sent to.

### Middleware

Softer: it resolves a session when there is one and blocks nothing. Use
it for a page that renders differently when signed in but is public
either way.

### RequireFresh

```go
r.Use(sess.RequireFresh(15 * time.Minute))
```

`Require` plus step-up. The session must exist and its credential must
have been verified within `maxAge`; past that, a `GET` or `HEAD` goes to
`SigninPath?reauth=1` so your sign-in page can say "confirm it's you",
and anything else answers 403.

Re-signing in calls `SignIn`, which rotates the session with a fresh
timestamp and satisfies the gate. So does a passkey assertion or an
authenticator-app code — [Passkeys](/docs/passkeys) and
[Second factors](/docs/second-factors) cover using one for step-up
instead of a full re-sign-in.

Freshness is measured from the session's `AuthTime`, which records when
the person last proved who they are. A session with none is never fresh,
nor is one whose time is ahead of the clock. If your own code signs
people in, set `AuthTime: time.Now()` at the moment their credential
checks out. A Keymail sign-in whose server reports no `auth_time` has
none, and is sent to `SigninPath?reauth=1&force=1`, which asks for an
emailed link, because signing in through Keymail again would bring no
time either.

`sessions.Fresh(sess, maxAge, now)` answers the same question directly,
if you want to step up in a handler rather than per route.

### When a session ends during a request

A slow upload can still be arriving when the person signs out. So a
request with a body has its session looked up twice: when the headers
arrive, and again when the body has. If the session ended in between,
reading the body returns `sessions.ErrEnded` and `sessions.Current` finds
nobody. `visit.ReadForm` and the generated actions then answer 403
"signed out", as `Require` does. If the database does not answer the second
time, they answer 500 and ask the person to try again.

Read the body before you begin a transaction. By default a store reads
through the connection that writes, and there is one. A transaction that is
open while you read the form holds it, so the session cannot be looked up:
after 3 seconds the form is refused with a 500.

In a handler of your own, `view.ReadForm(w, r)` does the same, and
`view.RequireForm` does it before your handler runs. If you read JSON, or call
`r.ParseMultipartForm`, ask before you write, because these can stop before
the end of the body:

```go
err := sessions.StillSignedIn(r)
if errors.Is(err, sessions.ErrEnded) {
	http.Error(w, "signed out", http.StatusForbidden)
	return
}
if err != nil {
	http.Error(w, "Something went wrong. Please try again.",
		http.StatusInternalServerError)
	return
}
```

## Reading the viewer

```go
uid, ok := sessions.UserID(r)     // int64
sess, ok := sessions.Current(r)   // the whole Session
```

`Session` carries `Subject`, `Method`, `AuthTime` and `At`. `Subject` is
your own identifier for who is signed in, kept as a string so plugins
never have to agree on a numeric type. `Method` names how the credential
was verified, in the plugin's vocabulary: `"password"`, `"magiclink"`,
`"magiclink+passkey"`.

`UserID` parses `Subject` as an `int64`. Past `Require` its `ok` holds
only for a plugin whose subject really is a numeric user id, and the
magic-link plugin's is an email address — see
[Magic links](/docs/magic-links) for what follows from assuming
otherwise.

## Pages stay out of the browser's cache

Every answer of your app to a request with a session cookie goes out with
`Cache-Control: no-store`, unless you set a `Cache-Control` yourself. See
[rastrillo](/docs/reference/rastrillo#pages-browsers-may-not-store).

## Redirecting after sign-in

```go
http.Redirect(w, r, sessions.SafeReturn(r, "/"), http.StatusSeeOther)
```

Never use a raw `return_to`. `SafeReturn` accepts only a same-site
absolute path — exactly one leading `/`, no scheme, no backslash, no
control characters — and gives you the fallback otherwise.

The control-character rule is not there for show. Browsers strip tab, CR
and LF from a URL before parsing it, so `/\t/evil.example` passes a bare
`//` check and still navigates scheme-relative off-site.

## Housekeeping

```go
sess.Sweep(time.Now())
```

Deletes expired rows, except one that a live session was copied from:
signing out needs it to find the copy. Expired sessions are already
refused on read, so this is hygiene rather than enforcement — call it
from a periodic job or at boot.

## Signed sessions for a hub

Use signed sessions when one hub signs people in for several apps on one origin, each at its own path. The hub keeps no database. It signs a cookie that lasts 15 minutes, and renews it until the 30-day session ends. Each app under it, a tenant, checks the cookie with the hub's public key.

Give the hub the signing key, and each tenant the public keys:

```go
// The hub
key, err := sessions.ParseSigningKey(os.Getenv("SESSION_KEY")) // carlos secrets set --app hub
if err != nil {
	logger.Error("session key", "err", err)
	os.Exit(1)
}
a, err := auth.New(auth.Config{
	Origin: "https://ppl.example", InstanceKey: instanceKey, Proof: guard, Mailer: mailer,
	Records: store, Pepper: pepper, Blind: true,
	Signed:  &sessions.Signed{Name: "ppl", Key: key},
})
if err != nil {
	logger.Error("auth", "err", err)
	os.Exit(1)
}
r.Handle("/_carlos/refresh", http.HandlerFunc(a.Refresh))
r.Post("/signout-everywhere", a.SignoutEverywhere)

// Each tenant
keys, err := sessions.ParsePublicKeys(os.Getenv("SESSION_KEYS")) // carlos env set --app tenant
if err != nil {
	logger.Error("session keys", "err", err)
	os.Exit(1)
}
s, err := sessions.New(sessions.Config{Origin: "https://ppl.example", Signed: &sessions.Signed{Name: "ppl", Keys: keys}})
if err != nil {
	logger.Error("sessions", "err", err)
	os.Exit(1)
}
r.Use(s.Middleware)
```

A tenant's session says who the person is, not that they belong to that
tenant: everyone the hub signs in has a session for every tenant under
it. Before a tenant shows anything beyond the person's own rows, check
that they are one of its members, for example with `idear`'s membership
gate ([Add-ons](/docs/addons)).

Mount `a.Refresh` on the hub at `/_carlos/refresh`, for every method. `auth` does not mount it for you. A tenant sends an expired cookie there, and the hub sends the browser back with a new one.

Sign-out ends the session in this browser only. A copy of the cookie can still be refreshed until "sign out everywhere" or the end of the 30-day session. To end every copy, post to `a.SignoutEverywhere`. Every copy stops working within 15 minutes.

Signed sessions have no second factors. Leave `SecondFactor` unset on the hub.

### Rotating the signing key

Rotate the signing key in this order. If the hub signs with a key id a tenant does not have, everyone is signed out of that tenant.

1. Run `rastrillo session-key k2`. Set both public keys on every tenant with `carlos env set`.
2. On the hub, make `k2` the signing key, and keep `k1`'s public key in `Keys`.
3. Remove `k1` everywhere after the 30-day session life. After a compromise, remove it at once: every cookie signed with it stops working within 15 minutes, and the people holding one sign in again.
