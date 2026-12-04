# OAuth device authorization grant

2026-12-04. Asked for by Paul, from Patrix: "Isn't everything that
Patrix does not API doable? Shouldn't we solve that?"

## The problem

Everything an app does is an operation an agent can call, but the
credential to call it is a person's to give, in a browser: an API token
is made on a page behind a session, and `oauth`'s authorization code
comes back by redirect to the client's own address. An agent that is
not the browser (a session on another machine, a script on a server, a
harness whose browser can't use the person's passkey) can't receive
that redirect. On 2026-12-04 publishing one page on patrix.cc took a
mailed sign-in link pasted by hand into a remote-controlled browser,
because the agent's browser could not use Paul's passkey.

## The answer: RFC 8628 beside the code flow

The device authorization grant splits the two halves: the agent asks
for a code, the person approves it in their own browser (where their
passkey works, on any device), and the agent polls for the token.
Nothing changes about who grants access: the approval is the same
person, signed in as recently, on the same approve page, and it makes
the same connection.

It is opt-in, `Config.Devices`. A device code invites a phishing
attempt the code flow does not (RFC 8628 §5.4: start a request, then
talk someone into approving it), so an app turns it on knowing that.

### The agent's half

`POST {base}/oauth/device_authorization`, form-encoded:
`client_id` (required: a registered client or a metadata document, as
for authorize), `resource` (required, one of the two doors, as for
authorize; refused `invalid_target`), `scope` (`read`, `write` or both;
`invalid_scope`). Rate limited per client address as registration is
(10 a minute). The answer:

```json
{"device_code": "…", "user_code": "KXWM-HQTD",
 "verification_uri": "https://site/oauth/device",
 "verification_uri_complete": "https://site/oauth/device?user_code=KXWM-HQTD",
 "expires_in": 600, "interval": 5}
```

The device code is 32 random bytes, kept as its SHA-256 only. The user
code is eight letters from RFC 8628's twenty consonants
(`BCDFGHJKLMNPQRSTVWXZ`, no vowels so no words), shown as two fours,
read back case-, space- and hyphen-insensitively, and kept as the
SHA-256 of its eight letters. Ten minutes to answer.

Then `POST {base}/oauth/token` with
`grant_type=urn:ietf:params:oauth:grant-type:device_code`,
`device_code` and `client_id` (which must be the requesting client's):

| State | Answer |
| --- | --- |
| waiting, polled more than a second sooner than the interval | `slow_down` |
| waiting | `authorization_pending` |
| denied | `access_denied` |
| expired | `expired_token` |
| approved | the tokens, once: access and refresh, as the code flow's |
| tokens already given | `invalid_grant`, and the connection ends, as a reused code's does |
| unknown | `invalid_grant` |

Refreshing is the code flow's, unchanged.

### The person's half

`GET {base}/oauth/device` is a browser route, behind the app's session
and CSRF middleware like authorize. The person must be signed in as
recently as for authorize (`Config.Fresh`) and allowed
(`Config.Allowed`); otherwise they are sent to sign in and come back.

- It draws a `Page` of kind `device`: a field for the code, filled
  with `user_code` when the address has one.
- `POST {base}/oauth/device` takes the typed code (same origin only).
- A code that names a waiting request draws the approve
  page the code flow draws (kind `approve`), with `Device` true and
  `UserCode` set, and a pending approval saved for it exactly as
  authorize saves one, bound to this person and naming the device
  request. The page must show the code and say to approve only a
  request the person started themselves, just now; there is no
  `ReturnHost`.
- A code that names nothing waiting draws the `device` page again with
  `Error`. Each person may enter ten codes in ten minutes, each counted
  before it is looked up so parallel guesses can't outrun the count;
  then the page says to wait. A `user_code` on a GET only fills the
  field, from anywhere: the code is looked up when the person sends it,
  so a link someone else sent (the phishing RFC 8628 §5.4 warns of)
  never lands on the approval in one click, and no page can spend the
  person's tries or save an approval in their name. With 20⁸ codes, ten minutes of life and a fresh
  sign-in needed per person, guessing someone else's live code is out
  of reach.

The approve form posts to `POST {base}/oauth/authorize`, as the code
flow's does. A pending approval that names a device request is decided
in place: approve makes the connection (its `ReturnHost` empty) and
marks the request approved with it, in one transaction, and draws a
`Page` of kind `approved` ("go back to the agent"); deny marks it
denied and draws the error page with `msgDenied`. Nothing redirects.

### Clients

Registration (RFC 7591) accepts `grant_types` naming
`urn:ietf:params:oauth:grant-type:device_code` when the app has
devices on. A client that names it may send no `redirect_uris`; such a
client can never use authorize (no redirect is allowed for it). The
answer's `grant_types` is what the client may use.

### Storage

One new table and one new column (migration 0002):

- `oauth_devices`: `hash` (the device code's SHA-256, primary key),
  `user_hash` (unique), `client_id`, `client_name`, `resource`,
  `requested`, `expires_at`, `polled_at`, `status` (`waiting`,
  `approved`, `denied`, `taken`), `connection`.
- `oauth_pending.device`: the device request's hash, empty for the code
  flow.

`Store` gains `SaveDevice`, `DeviceByUser`, `AnswerDevice` and
`PollDevice`, each one transaction on the one writer, so an approval
and a poll can't interleave: a request is taken exactly once.

### Metadata

With devices on, the server document adds
`device_authorization_endpoint` and the grant type to
`grant_types_supported`.

## What an app does

Set `Config.Devices`, register the two new routes (they come from
`Routes()` like the rest, `/oauth/device` marked `Browser`), and draw
the two new page kinds and the approve page's `Device` form of itself.

## Not in this

- The dashboard's grants (plaza): the same flow for a grant token is
  plaza's to add, on its own records, after this.
- A CLI that runs the flow for an agent: `curl` is enough to start.
