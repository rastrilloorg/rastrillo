# 🤖 op

`amadan.net/rastrillo/rastrillo/op`

What operations and both of their doors share: the refusals an operation
returns, the input types that remember whether a field was sent, and the
descriptor that names an operation for any transport. `rastrillo
generate` writes one operation per action to `gen/ops/<name>/`;
[JSON API](/docs/api#writing-an-operation-by-hand) says how to replace
one.

## Refusals

```go
type Invalid struct {
	Fields map[string]string
	AsSent bool
}
type NotFound struct{}
type Forbidden struct{ Reason string }
type Conflict struct{ Message string }
type HumanOnly struct{ ID string }
```

An operation returns one of these to refuse a call. All five are values,
so match them with `errors.As`:

```go
var inv op.Invalid
if errors.As(err, &inv) {
	// inv.Fields names what was wrong
}
```

`Invalid.Fields` is keyed by manifest field name, such as `Title`. The
page door puts each message beside its field, and the API door turns the
key into its wire name. When `AsSent` is true, the API and MCP report
the keys under the names the client sent. `NotFound` is the answer both
for a row that does not exist and for one that is not the caller's.
`Forbidden.Reason` is for your logs and never reaches the response.
`Conflict.Message` is safe to show. `HumanOnly` is what `Check` returns
when a token or an agent calls an operation only a person may call; the
API and MCP answer it as `human_only`.

`Invalid.Error`, `NotFound.Error`, `Forbidden.Error`, `Conflict.Error`
and `HumanOnly.Error` are for log lines: `invalid: Amount, Title` (the
field names, sorted, never the messages), `not found`,
`forbidden: <reason>`, `conflict: <message>` and `human only: <id>`.

## Check and DefaultPolicy

```go
func Check(ctx context.Context, rc *rastrillo.Ctx, o rastrillo.Operation) error
func DefaultPolicy(ctx context.Context, a rastrillo.Actor, o rastrillo.Operation) error
func PublicReads(policy func(context.Context, rastrillo.Actor, rastrillo.Operation) error, resources ...string) func(context.Context, rastrillo.Actor, rastrillo.Operation) error
```

`Check` is the one place both doors ask who may do what. Call it first in
any operation you write by hand. It asks, in order:

1. An operation with `HumanOnly` set is refused, as `HumanOnly`, for
   any token or agent. A person's own token is refused too, since an
   agent may be holding it.
2. A read-only token on a `Write` operation is refused.
3. A scoped operation with no `Subject` is refused.
4. If `rc.Authorize` is set, its error is the answer. Return `nil` to
   allow, or `Forbidden` or `NotFound` to refuse. `Check` returns your
   error unchanged, and the door that called it answers it the way it
   answers the same error from an operation: the API by its errors
   table, a page with its 403 or 404 page. An error neither recognises
   is a 500.
5. Otherwise `DefaultPolicy` decides.

The first three run before your policy, so no policy can let an agent
call a human-only operation, let a read-only token write, or let a
caller with no subject reach a scoped row.

`DefaultPolicy` allows a scoped operation, because the owner filter keeps
the caller to their own rows. It allows an unscoped operation for a
signed-in person and for the app itself. It refuses an unscoped
operation, reads included, to a visitor who has not signed in, because
those tables are often admin tables. It refuses one to a token, because
your pages may guard those tables with middleware the API cannot see. To
allow visitors or tokens, say so in your `Authorize` and call
`DefaultPolicy` from it for everything else.

`PublicReads` is how you show an unscoped resource to visitors. It lets
any page caller read the resources you name, whether they have signed
in or not, and passes every other request to your policy. Nil means
`DefaultPolicy`.

```go
return &rastrillo.Ctx{DB: db, Authorize: op.PublicReads(authorize, "ticket_types")}
```

## Opt and Some

```go
type Opt[T any] struct {
	Value T
	Set   bool
}

func Some[T any](v T) Opt[T]
```

`Opt` is a field a request may or may not carry. After decoding, `Set` is
true when the member was sent, whatever its value, so an explicit `0` is
present and a missing member is not. Use it for every field of a create
or update input: an update then changes only the fields the client sent,
and `{}` changes nothing.

`Opt.UnmarshalJSONFrom` refuses `null`. No manifest field is nullable, so
a `null` is a client bug and is reported on that field.
`Opt.MarshalJSONTo` writes the value, or `null` when unset. `Some` makes a
present `Opt` in Go code.

## Money and Nullable

```go
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type Nullable[T any] struct {
	Value T
	Set   bool
	Null  bool
}
```

`Money` is an amount on the wire: `amount` in the currency's minor unit
and `currency` as an ISO 4217 code. Leave `currency` out of a request to
use the manifest's default on a create, or to keep the stored currency on
an update. The operation checks the code; this package does not.

A required money field is `Opt[Money]`. An optional one is
`Nullable[Money]`, which is `Opt` plus a `Null` flag. A JSON `null` sets
both `Set` and `Null`: the member was sent, and it asks to clear the
field. `Nullable.UnmarshalJSONFrom` is the only decoder here that accepts
`null`. `Nullable.MarshalJSONTo` writes `null` when unset or `Null`, and
the value otherwise.

`Nullable.IsNullable` is always true. It is the marker `DecodeInput` reads
to accept `null` for a field. `Opt` does not have it.

`Money.UnmarshalJSONFrom` reads `{"amount": 1490, "currency": "USD"}`.
`amount` is required and `currency` may be left out; any other member is
refused.

## DecodeInput

```go
func DecodeInput(data []byte, dst any) error
```

`DecodeInput` decodes one JSON object into `dst`, a pointer to a struct,
with the rules both doors share. `api.Decode` calls it on the body it
read, and every generated `Descriptor.Invoke` calls it on its
arguments, so the two cannot drift. It refuses an unknown member, a
member sent twice, a wrong type, or `null` outside a `Nullable` field.
It returns each as an `Invalid` keyed by the member's name as sent,
with `AsSent` set. A value that is not one JSON object is an `Invalid`
with no fields; the door says what to send instead.

## EncodeCursor and DecodeCursor

```go
func EncodeCursor(createdAt string, id int64) string
func DecodeCursor(s string) (createdAt string, id int64, ok bool)
```

A list's `next_after` is the last row's `created_at` and `id`, encoded as
one opaque string. `DecodeCursor` reverses it: `""` is the first page,
and anything `EncodeCursor` could not have made answers `ok == false`,
so a hand-edited cursor is refused rather than read as some other place
in the list.

## Descriptor

```go
type Descriptor struct {
	rastrillo.Operation
	Exposed     bool
	Description string
	Confirm     string
	Destructive bool
	Idempotent  bool
	InQuery     bool
	Input       json.RawMessage
	Result      json.RawMessage
	Invoke      func(ctx context.Context, rc *rastrillo.Ctx, input json.RawMessage) (any, error)
}
```

`Descriptor` names one operation for any transport. The embedded
`rastrillo.Operation` gives its ID, resource, scope and access.
`Exposed` says whether the resource is on the API. `Confirm` is the
sentence an agent shows before a write. `InQuery` means the API serves
the read at GET, with its input in the query string. `Input` and
`Result` are JSON Schema, and both are required. `Invoke` decodes
`input` with the API door's rules and calls the operation.

`Destructive` means a call may change or remove what is already there;
false means it does not. `Idempotent` means two calls with the same
input leave the state one call would. MCP sends both to clients as
hints, and `rastrillo generate` sets them: see
[MCP](/docs/mcp#the-flags).

## None

```go
type None struct{}
```

`None` is the result of an operation that has nothing to return. Its
result schema is `{"type":"null"}`. As an input it is an empty object,
for an operation that takes no arguments. It can only be a whole input
or result. `Define` refuses a field of type `op.None`, because JSON
writes that field as `{}`, not `null`.

## Define, Spec and Named

```go
type Spec struct {
	Description string // first sentence is MCP's title
	Confirm     string
	Access      rastrillo.Access
	Destructive bool
	Idempotent  bool
	Scoped      bool   // rows belong to one person: Check needs a subject
	InQuery     bool   // a read the API serves at GET, input in the query
	HumanOnly   string // why only a person may call it
}

type Named[In, Out any] struct {
	Descriptor Descriptor
}

func Define[In, Out any](id string, spec Spec, run func(context.Context, *rastrillo.Ctx, In) (Out, error)) *Named[In, Out]

func (named *Named[In, Out]) Call(ctx context.Context, rc *rastrillo.Ctx, input In) (Out, error)
```

`Define` declares a hand-written operation that the page, the API and
MCP all serve from one function. The page calls `Call` with typed input.
The API and MCP call `Descriptor.Invoke`, which runs `Check`, then
decodes the JSON with `DecodeInput` into a fresh `In`, then calls `run`.
`Call` runs `Check` before `run` too. A refused caller never reaches
`run`; the refusal comes before any input error.

```go
var Publish = op.Define("posts.publish", op.Spec{
	Description: "Publish a draft post.",
	Access:      rastrillo.Write,
	Scoped:      true,
}, publish)
```

The descriptor's ID is `id`, its resource is the part before the dot,
and `Exposed` is true. `Input` and `Result` are derived from `In` and
`Out`. A result of `None` makes `Invoke` return nil.

`Define` panics, as `regexp.MustCompile` does, when the declaration
would fail at a door. It panics when:

- the ID is not `<area>.<verb>` in lowercase letters, digits and
  underscores, or its tool name `<area>_<verb>` is over 64 characters;
- `Description` is empty, `Access` is not `rastrillo.Read` or
  `rastrillo.Write`, or `run` is nil;
- `In` is not a struct, or `Out` is not a struct or `None`;
- `In` or `Out` is a struct that JSON doesn't write as an object, such
  as `time.Time`;
- a field's JSON name or type can't be described, or `CheckFlags`
  refuses the flags;
- `InQuery` is set on a write, or on an input with a field that is not a
  string, number or bool.

## CheckFlags and FenceVerbs

```go
func CheckFlags(descriptor Descriptor) error

var FenceVerbs = []string{
	"cancel", "refund", "revoke", "reject", "remove", "withdraw",
	"discard", "disconnect", "rotate", "regenerate", "replace", "delete",
	"send", "resend", "purge",
}
```

`CheckFlags` refuses a read marked `Destructive`, and a write whose ID,
after its last `.`, starts with one of `FenceVerbs` but isn't
`Destructive`. So a verb that undoes or sends something can't be marked
safe by forgetting the flag. `mcp.New` runs it on every descriptor, and
the generator's tests run it on every generated one.

## ResponseGuard

```go
type ResponseGuard func(ctx context.Context, actor rastrillo.Actor, descriptor *Descriptor, input json.RawMessage, result any) error
```

A `ResponseGuard` checks whether the actor may still see the result,
such as whether each note in a search result is still in a team they
belong to. `mcp.Config.Guard` runs it with the fresh actor before the
headers and before each 64 KiB of an answer. `descriptor` is the
operation that ran, `input` the arguments as sent, and `result` the
value `Invoke` returned. For the tool list, `descriptor` and `input` are
nil and `result` is the `[]Descriptor` that was listed.

A guard must have no side effects: it must never run the operation
again or change state. It runs last, so put a slow check against
another service before your own revision and link checks. Check the
revision and links closest to the bytes going out.
