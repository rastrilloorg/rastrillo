# Area A1: identity and sessions

How a person proves who they are, and how the app remembers it: magic
links and keymail, passkeys, authenticator apps, passphrases, recovery
codes, the session cookie and its row, the sealed cookies the sign-in
screen uses, and the rate limits and proof of work in front of them.

Look first at:

- **Fixation and session lifetime.** `sessions/sessions.go`,
  `sessions/refresh.go`, `sessions/signed.go`: is a new session minted
  on every sign-in and step-up; does sign-out or revocation kill every
  copy; can a pending half-session (`secondfactor/secondfactor.go`) be
  used as a full one?
- **Token reuse.** Magic links (`auth/sendlink.go`, `auth/confirm.go`,
  `auth/recordlinks.go`), account-link and recovery tokens
  (`secondfactor/recovery.go`), pow challenges (`pow/recordnonces.go`):
  single use under concurrent requests, bound to the address and
  browser they were issued for, expiry checked on the server.
- **Timing.** Comparisons of secrets, codes and hashes; whether "no
  such account" and "wrong code" take the same path and the same time;
  `password/hash.go` parameters.
- **`clientip` spoofing against rate limits.** `clientip/clientip.go`
  and every limiter that keys on it (`signin/limit.go`,
  `password/limit.go`, `auth/attempt.go`, `pow/attempts.go`): can a
  client choose its own key with `X-Forwarded-For`, or exhaust another
  person's budget?
- **Redirects after sign-in.** `internal/returnto/returnto.go`: every
  form of an off-site path (`//`, `/\`, encoded slashes, control
  characters, a base path).
- **Sealed cookies.** `internal/sealedcookie/sealedcookie.go`: key
  separation between cookie purposes, replay of an old cookie, what is
  trusted after opening.
- **Mail.** `mail/`: header injection through names and subjects, and
  whose address a link is sent to.
- **Key material.** `crypto/`, `keyring/`, `vault/`: nonce reuse,
  context strings, what a server operator can unwrap. In `crypto/js/`,
  the browser twin of v2: a backend admitted on too little, and any
  path that seals, opens, signs or verifies after admission failed.
