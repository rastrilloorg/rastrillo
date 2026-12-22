# Sign-in and sessions

Adding sign-in to an app that has none, step by step: skill/add-signin.md.

## The session core

- `sessions` keeps a SQLite row and a cookie per session (`__Host-`
  prefixed on https), with a 30-day TTL by default.
- Viewer: `sessions.UserID(r)` (int64, ok) or `sessions.Current(r)`
  (Subject, Method, AuthTime, At). Past `Require`, `ok` holds only when
  the plugin's Subject is a numeric user id (see magic links below).
- `s.Require`: signed-out GET/HEAD redirects to `SigninPath` with a
  same-site `return_to`; the rest 403. `s.Middleware` only resolves.
- Sign-in redirects go through `sessions.SafeReturn(r, "/")`, never a
  raw `return_to`. `s.Sweep(time.Now())` deletes expired rows.
- `s.RequireFresh(maxAge)` step-up: past maxAge, GET/HEAD adds
  `reauth=1`, and `force=1` (send a link) for Keymail with no
  `auth_time`. No AuthTime is never fresh: a plugin of your own sets
  `AuthTime: time.Now()`. Re-signing-in, a `passkey` assertion
  or a `totp` code rotates fresh. 2FA: `secondfactor.New` is the gate;
  `Config.SecondFactor` = `g.Hold`; `g.Add(pk, tp)`; a factor completes
  `g.Pending(r)` via `g.Complete`. Merge `secondfactor.Schema` AFTER
  `passkey.Schema` (it adopts passkey's old tables). Lost factor: a
  recovery code redeems at POST `/signin/recovery`
  (`g.SignInRecovery`), minted by `g.RegenerateRecoveryCodes` behind
  `RequireFresh`. docs/site/second-factors.md

## The default sign-in (`signin`)

An `--auth=signin` app's `newSignins` calls `signin.New(signin.Config{
Auth, Sessions: app.auth.Sessions(), DB, Origin, Key (crypto.Derive of
the instance key), Proof, Ways: signin.Passkey | signin.Passphrase,
Render, Steps})`; `signin.Authenticator` (address and code alone) is
opt-in, never a default; routes get `app.signins.Mount`
beside auth's and `Gate` as a guard before them; the screen handler
calls `app.signins.Fill(&state)`. The authenticator and passphrase sign
in through `auth.Admit`, a passkey through passkey's discovery, which
asks `Authorize`; the email link is always a way in. After a link
sign-in, a person with no added way gets "Sign in faster next time"
until they add one or press Not now (Keymail sign-ins skip it). The
screen leads with the way the browser used last; Sign-in options is
`/account/signin`. Sign-up details are a `signin.Step{Path, Needed:
func(ctx, subject) (bool, error)}`: mount the page in the owned group
and, once saved, call `app.signins.Next(response, request)` (it reads
`return_to`). `Ways: 0` is link only. `New` refuses records mode,
`BlindLinks` and `SecondFactor`; with `SubjectFor`, set `Lookup`. Merge
`signin.Schema` after `totp.Schema`. docs/site/signin.md

## Password plugin traps

`password.New` needs `Sessions`, `Lookup`, `RenderSignin`; nil `Create`
disables signup, and `RenderSignup` is required whenever `Create` is
set. Any `Create` error reads as a duplicate email unless it wraps
`password.ErrRefused` (via `password.Refuse(msg)`). Signin and Signup
share a per-email failure budget answering 429 (IP throttling belongs
to deployment). `New` needs `Proof` (an unbound `*pow.Guard`, else
`ErrProofMode`) or `ProofOff`, else `ErrProofUnset`.
docs/site/passwords.md

## Magic links

`rastrillo/auth`: sign-in by emailed link, upgrading to the keymail
ceremony where the address has one. `auth.New` with
`Begin`/`Callback`/`Verify`/`Signout` and `RequireSession`, same
`sessions` core, `Proof`/`ProofOff` as for `password`. `Begin` checks
the proof before the limiter, refuses to `?err=check&rec=1`, and
`SigninState(r)` carries `.Proof` (render it) and `.ReturnTo` (post it
as `return_to`). **Mount `Verify` on GET *and* POST:** GET draws a Sign
in button and spends nothing, POST redeems, so a mail scanner can't
spend the link; GET alone 405s. **Under `auth`, never
`sessions.UserID`:** the Subject is the verified email, so it returns
`(0, false)` and the owner seam would scope every query to `user_id =
0`. Use `auth.From(r)` or `sessions.Current(r)` and map the address to
your user's id first. docs/site/magic-links.md

**No database (a home or hub):** `auth.Config{Records, Pepper, Signed: &sessions.Signed{Name, Key}}` keeps users and links in `objrec` and signs 15-minute cookies; mount `app.auth.Refresh` at `/_carlos/refresh`. A path-routed tenant only verifies: `sessions.Config{Signed: &sessions.Signed{Name, Keys}}`; its session proves who, not membership, so check its members (`idear`) before anything but the person's own rows. `Blind` stores only the email's HMAC. No `SecondFactor`. docs/site/sessions.md

**Sign-in screen:** set `auth.Config.SigninScreen: true` and render
`{{template "signin" (dict "L" $L "State" .Signin "Brand" .Brand)}}`
(title: `signin-title`) in the `stage` shell, from `state :=
app.auth.SigninState(request)` (set `state.Passkey` if passkey
discovery is mounted), then `app.auth.PrepareSigninResponse(response,
state)` before rendering; make that handler `RenderConfirm` too, as an
`--auth=signin` app's `signinScreen` is. Mount `POST /signin/forget` →
`app.auth.Forget`. `SigninOneWay: true` draws one way in per page, with
"Other ways to sign in" (`?ways=1`, `?way=`); set `state.Federated`
(`auth.FederatedDoor{Provider, Href, Label}`) for Oficina ID or
Google and `state.AppProblem` for your refusal text. After federated
sign-in, before writing the response, take `jar :=
app.auth.RememberJar()` and call `jar.EndAttempt(response)`, then
`jar.Remember(response, lastsignin.Record{Method:
lastsignin.MethodFederated, Provider: lastsignin.ProviderGoogle,
Address: address})`. With passkeys, serve `passkey.JS()` and
`passkey.ProbeJS()` beside `webauthn.JS()`, set the URLs (`ScriptURL`,
`ProbeURL`, `ModuleURL`) on `state.Passkey`, render `signin-head` in the
page's `head-early` block, and wire `passkey.Config.Remember:
app.auth.RememberJar()`. An admission check in front of `Begin` answers
refusals with `app.auth.AnswerAsSent(response, request)`, never its own
`?sent=1`.

**Brand the sign-in screen before you hand the app over.** It is the
first page everyone sees, and a new app's is a placeholder: a mark and
a pattern generated from its name. Shipping that screen isn't finished
work. Give it one idea of its own, drawn from what the app is for, so no
two apps look alike:

- **Pitch:** add `"Pitch"` to `brand` in `auth.go`: one line saying what
  the app does for the person signing in, in their words.
- **Mark:** the app's logo (`rastrillo brand --logo`, skill/tooling.md),
  or the generated mark until there is one.
- **Colour:** the app's own accent, set with `--rst-*` tokens in its CSS
  (skill/design.md) for light and for dark, not the shipped theme's.
- **Backdrop:** in `templates/signin.html`, `{{define "backdrop"}}` with
  a picture or an inline SVG that belongs to the app's subject. An image
  is `<img src="{{path $ (asset "static/backdrop.webp")}}" alt="">`; it
  fills the page behind the card. `{{stageArt "..."}}` with another word
  is still the generic pattern. Draw it for dark too: colour an inline
  SVG by class from your CSS. Keep it quiet enough that the card leads.

The card is one centred column at every width: never lay it out with the
brand beside the form. `HideBrand` leaves the brand out, for a mark of
your own around the card. Put the personality around the form, never in
it: leave the controls, focus order and contrast alone. Look at the page
at 390px and on a desktop, in light, dark, forced colours and reduced
motion, before you call it done.

**CSP:** `form-action 'self'` covers a form's whole redirect chain, so
`Begin`'s 303 to a keymail server is refused. With `SigninScreen` on,
keymail continues on your own page and `form-action` stays `'self'`.
Only a hand-built sign-in page with the screen off adds the keymail
origin:
`CSPAllow: map[string][]string{"form-action": {"https://keymail.dev"}}`.
`auth.Config.KeymailServers` limits which keymail servers are trusted;
other addresses get a link. Nil (the default) trusts any delegated
server but dials public addresses only;
`[]string{}` turns Keymail off.
