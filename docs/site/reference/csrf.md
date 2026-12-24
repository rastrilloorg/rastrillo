# 🤖 csrf

`amadan.net/rastrillo/rastrillo/csrf`

Same-origin enforcement for state-changing requests. No tokens, nothing
to thread through a template.

## Protect

```go
func Protect(origin string, opts ...Option) func(http.Handler) http.Handler
```

Middleware refusing cross-origin requests with any method but `GET`,
`HEAD` and `OPTIONS`. Mount it app-wide, above your route groups:

```go
r := chi.NewRouter()
r.Use(csrf.Protect(origin))
```

Mounting it once at the top is what makes a route you add six months
from now protected by default, instead of protected by someone
remembering.

`GET`, `HEAD` and `OPTIONS` pass through. They are not state-changing,
and an app that mutates on `GET` has a different problem this package
cannot fix.

To let a machine through on one path, pass [`Exempt`](#exempt).

## Option

```go
type Option func(*options)
```

A setting for `Protect`. `Exempt` is the only one today. Existing calls
to `Protect(origin)` need no change.

## Exempt

```go
func Exempt(paths ...string) Option
```

Lets every method on the named paths through without browser evidence.
Use it for a path that a server calls, such as
a payment provider's webhook or a `carlos schedule` tick. A server sends
no `Sec-Fetch-Site`, `Origin` or `Referer`, so `Protect` would refuse
every call.

```go
r.Use(csrf.Protect(origin, csrf.Exempt("/stripe/webhook", "/jobs/sync")))
```

Under a [`basepath`](/docs/reference/basepath), name the path without the base, as above, and register the webhook at its product URL, such as `https://example.com/acme/stripe/webhook`. On the instance's own hostname the call gets a redirect, and webhook senders do not follow one. A `carlos schedule` tick reaches the app on either host.

**An exempt path is not checked by `Protect` at all.** Its handler must
check its own credential first and refuse the request if the check
fails. Without that check, any site on the internet can post to it.

A webhook checks the provider's signature. Stripe signs `t + "." + body`
with HMAC-SHA256 and sends the result in the `Stripe-Signature` header.
Check it before you read anything else from the payload:

```go
func stripeWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !validStripeSignature(body, r.Header.Get("Stripe-Signature"), endpointSecret, time.Now()) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var event struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	log.Printf("stripe event %s (%s)", event.ID, event.Type)
	w.WriteHeader(http.StatusNoContent)
}

// validStripeSignature reports whether header is a Stripe-Signature for
// body made with secret, within five minutes of now.
func validStripeSignature(body []byte, header, secret string, now time.Time) bool {
	if secret == "" {
		return false
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || now.Sub(time.Unix(sec, 0)).Abs() > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range sigs {
		if got, err := hex.DecodeString(s); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}
```

A schedule tick checks the bearer token with [`carlos.Tick`](/docs/reference/carlos#tick):

```go
func syncTick(w http.ResponseWriter, r *http.Request) {
	if !carlos.Tick(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// The platform called this. Do the work.
}
```

A path matches only when the request's path, as it was sent, is exactly
the one you named. `"/hook"` does not exempt `/hook/`, `/HOOK`, `/hook/x`
or an encoded spelling such as `/%68ook`, so nearby routes stay
protected.

Write the path as it reads. The request must encode what a URL cannot
carry as it is, in capitals, and nothing else: `"/café!"` exempts
`/caf%C3%A9!`, but not `/caf%C3%A9%21`.

`Exempt` panics if a path is empty or does not start with `/`, so a typo
stops the app at startup instead of making the webhook return `403`.

## SameOrigin

```go
func SameOrigin(r *http.Request, origin string) bool
```

The predicate `Protect` applies, exported for a handler that needs the
same judgement outside the middleware.

Evidence is checked in order of quality. `Sec-Fetch-Site` first: the
browser sets it, page script cannot forge it, and it is unambiguous.
Then `Origin`, sent on cross-origin state-changing requests and reliable
when present. Then `Referer`, for the shrinking set of clients sending
neither.

## Why no tokens

A synchroniser token has to be minted, stored, embedded in every form
and validated — four places to get it wrong, and the failure mode is a
form that mysteriously rejects a legitimate submission.

The header check needs none of that and is stronger against the attacks
that matter, because `Sec-Fetch-Site` cannot be set by the page mounting
the attack. The cost is that a client sending none of the three headers
on a state-changing request is refused, which for an app served to
browsers is the right answer anyway.
