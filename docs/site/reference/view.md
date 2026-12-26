# 🤖 view

`amadan.net/rastrillo/rastrillo/view`

The plain HTTP-response helpers a generated action needs against a
`*rastrillo.Ctx`. Hand-written handlers are welcome to use them and
equally welcome not to.

## Render

```go
func Render(ctx *rastrillo.Ctx, w http.ResponseWriter, page string, status int, data any)
```

Renders a named page at an explicit status. The status is a parameter
because the commonest render in a form app is a 422 re-render, not a
200.

A nil renderer on the `Ctx` logs and answers 500 instead of panicking
mid-response.

## Fail

```go
func Fail(ctx *rastrillo.Ctx, w http.ResponseWriter, r *http.Request, what string, err error)
```

A safe 500. The real error goes to the logger with `what` as context,
and the response body says nothing about it.

That split is the point. An error string is written for an operator
reading logs, and it routinely names a table, a path or a query — none
of which belongs in a response to someone who may have caused the error
deliberately.

What the caller *does* get is a reference: `Fail` mints one
([`rastrillo.NewRef`](/docs/reference/rastrillo)) and puts it in both
places — the log line, under `ref`, and the page. Six characters is
what a person will actually quote down a phone line.

The response itself is your own error page when
[`Ctx.ErrorPage`](/docs/reference/rastrillo) is wired, JSON when the
client sent `Accept: application/json`, and plain text otherwise. `r`
may be nil for a caller with no request in scope; that is the plain-text
case too.

## NotFound and Forbidden

```go
func NotFound(ctx *rastrillo.Ctx, w http.ResponseWriter, r *http.Request)
func Forbidden(ctx *rastrillo.Ctx, w http.ResponseWriter, r *http.Request)
```

The same three answers at 404 and 403, and neither logs or carries a
reference: there is nothing to look up afterwards.

`Forbidden` says nothing about what exists. "You can't see this" and
"there is nothing here" are deliberately the same amount of information
beyond the status itself — see [Scoping](/docs/scoping).

## Refuse

```go
func Refuse(ctx *rastrillo.Ctx, w http.ResponseWriter, r *http.Request, what string, err error)
```

Answers an operation's error the way a page must. An `op.NotFound` is
the 404 page and an `op.Forbidden` the 403 page, so a page says what the
API door says for the same id and the same caller. Anything else is
`Fail`'s 500, logged with `what`. A `Forbidden`'s `Reason` is logged at
Info and never sent.

Generated actions call it after every operation call that has no form
to show a refusal on. A hand-written handler that calls an operation
can do the same.

## ReadForm

```go
func ReadForm(w http.ResponseWriter, r *http.Request) bool
```

Limits the body to 1 MiB and parses it as a URL-encoded or multipart form.
When it returns false it has answered, so return:

- 400 "Bad request." for a form that is malformed, too large or did not arrive
  whole;
- 403 "signed out" when the person's session [ended while the body
  arrived](/docs/reference/sessions#sessions-that-end-meanwhile);
- 500 "Something went wrong. Please try again." when the session could not
  be looked up again.

Call it before any database work. In an action, use
[`visit.ReadForm`](/docs/reference/action#reading-a-form).

If middleware has already parsed the form, for example with `r.FormValue`,
`ReadForm` uses that result. A form that broke off is still refused, but one
that is malformed or over the limit is not.

## RequireForm

```go
func RequireForm(limit int64) func(http.Handler) http.Handler
```

Middleware that gives the same answers as `ReadForm` before your handler runs.
`limit` is the most bytes the form may have, and all of it is held in memory.
Use it on each route whose handler reads fields with `r.FormValue` or
`r.PostFormValue`, because they do not report a form that broke off.

Put it after the middleware that decides who may post, such as `Require`, and
before any middleware that reads the form. A body that is not a form gets a
400. A GET, or a request without a body, goes through.

Do not put it on a route that streams an upload, or on Rastrillo's own sign-in
handlers. They read the body themselves.

## ParseID

```go
func ParseID(r *http.Request) (int64, bool)
```

Reads the `{id}` path value as an `int64`.

A malformed id answers `false`, and your handler should turn that into a
404, not a 400. "That is not a valid id" and "that id is not yours"
should be indistinguishable from outside — see
[Scoping](/docs/scoping).
