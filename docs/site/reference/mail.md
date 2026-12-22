# 🤖 mail

`amadan.net/rastrillo/rastrillo/mail`

The one outbound-email surface.

## Sender

```go
type Sender interface {
	Send(ctx context.Context, to, subject, body string) error
}
```

Signature-compatible with `signin`'s Mailer on purpose, so
[`auth`](/docs/reference/auth) takes either without an adapter.

The context is honoured. A whole SMTP conversation is bounded by your
deadline, or by 30 seconds if you pass one without. Before that, a
wedged relay could block the caller indefinitely — long enough to hold
SQLite's single writer, which is why apps ended up with rules about
never sending inside a transaction.

## SMTP and FromEnv

```go
func SMTP(host, port, from, user, pass string) Sender
func FromEnv(prefix string, logger *slog.Logger) Sender
```

`FromEnv` gives an app the mail it can start with. On CARLOS, once
`carlos email enable` has switched mail on for the app, it sends
through the platform, as `FromCarlos` does below. Otherwise it reads
`<prefix>_SMTP_{HOST,PORT,FROM,USER,PASS}`. With HOST or FROM missing it
warns once and gives you `Logged` instead — an unconfigured standalone
instance is expected, not an error. A half-configured platform mail is
warned about and falls back the same way.

A relay other than this machine must offer STARTTLS, or the send fails.
Without it, anyone on the network path could read the message, including
a sign-in link. If the relay is on a network you trust and has no
certificate, a sidecar say, set `<prefix>_SMTP_PLAINTEXT=1`.

Header injection is refused: a `to` or `subject` containing a newline is
rejected instead of sent. That is the whole CRLF injection class, and
refusing at the boundary means no caller has to remember to sanitise.

## On CARLOS: FromCarlos and Submit

```go
func FromCarlos(prefix string, logger *slog.Logger) (Sender, error)
func Submit(socket, token, from string) Sender
```

Use `FromCarlos` where your app refuses to start without mail. It picks
the transport:

- `CARLOS_MAIL=submit`: the platform sends for you, and the app holds no
  mail credential. The From address is `<prefix>_MAIL_FROM`.
- Otherwise: SMTP from `<prefix>_SMTP_*`, exactly as `FromEnv`.
- Neither: an error. There is no `Logged` fallback.

Under submit it is also an error when `CARLOS_CONTROL_SOCKET`,
`CARLOS_ADMIN_TOKEN` or `<prefix>_MAIL_FROM` is missing. The CARLOS agent
sets `CARLOS_MAIL` itself; do not set it in your environment. The
platform delivers `<prefix>_MAIL_FROM` once `carlos email submission on`
has run for your app.

```go
mailer, err := mail.FromCarlos("CARLOS", logger)
if err != nil {
	return err // refuse to start
}
```

Submit sends one message to `POST /v1/mail` on the control socket. A
refusal is a `*mail.SubmitError` with the platform's status, code and
`RetryAfter`:

```go
type SubmitError struct {
	Status     int
	Code       string
	RetryAfter time.Duration
}

func (refusal *SubmitError) Error() string
func (refusal *SubmitError) Temporary() bool
```

| Status | Code | What to do |
|---|---|---|
| 400 | `CodeBadRequest`, `CodeRejected` | Fix the message. |
| 403 | `CodeFromNotAllowed`, `CodeRouteNotOnBox`, `CodeSubmissionOff` | Fix the configuration. Retrying will not help. |
| 429 | `CodeCapReached`, `CodePaused`, `CodeRate` | Try again after `RetryAfter`, from your own queue. |
| 503 | `CodeMailerUnavailable` | Already retried 3 times, after 1, 2 and 2 seconds, within your deadline. |

Each constant is the platform's code, so `CodeCapReached` is
`"CAP_REACHED"`. A 401 means the platform refused `CARLOS_ADMIN_TOKEN`;
its `Code` is empty.

A 429 is returned at once and never retried, because the platform is
asking you to slow down. rastrillo has no mail queue, so an app that
must not lose a message keeps its own. `Temporary()` is true for 429 and
503.

```go
var refusal *mail.SubmitError
if errors.As(err, &refusal) && refusal.Temporary() {
	retryAt := time.Now().Add(refusal.RetryAfter)
	// queue it for retryAt
}
```

A 200 that does not name the sent message is `mail.ErrUnconfirmed`.
The message may have gone, so it is not retried. Check the mail log
before you send it again.

`mail.ErrMaybeSent` marks any failure after the message may have left:
a transport error once the request was fully written, or an error
reading a 200's answer. The SMTP sender returns it when the end of DATA
gets no answer. A relay that answers the end of DATA with an error
code, such as `451`, did not take the message, so that error is not
marked. A failure of `QUIT` after the relay's `250` is ignored. Both
`ErrMaybeSent` and the underlying error match `errors.Is`. Dial errors
and errors before the request is written are not marked. Do not retry
such a send without checking whether it arrived.

Submit encodes the message as SES expects: a Subject or display name
that is not ASCII is RFC 2047 encoded, and the body is quoted-printable.
Pass the Subject as plain text. Encoded words you pass are decoded and
checked like any other text, then encoded again. It refuses, before
sending:

- a recipient with a display name;
- a recipient, List-Id, Message-Id or unsubscribe URL that is not ASCII;
- a control character or line break in any header value, written out
  or inside an encoded word;
- text that is not UTF-8;
- a header line over 998 characters that is not encoded text, such as
  a very long unsubscribe URL;
- a message over 10 MiB once encoded.

Encoded headers are folded between encoded words. Plain text, addresses
and URLs are never folded, because folding can change their spaces.

It sends at most two messages at once per process, because the platform
answers a third with 429.

## Logged

```go
func Logged(logger *slog.Logger) Sender
```

`Logged` writes a warning and logs the message instead of sending it.
For list mail with `HTML`, it returns an error without logging the
message.

This is what [`auth`](/docs/reference/auth) falls back to when you
configure no mailer. A magic link is a live credential: anyone who can
read the log, a log service among them, could ask for a link to
someone's account and sign in with it. So `Logged` prints a message's
text only under `rastrillo dev`, which sets `RASTRILLO_DEV=1`, while the
app listens on a loopback address alone, such as `-addr 127.0.0.1:8080`.
A live app behind a proxy on the same server also listens on loopback,
so loopback alone is not enough. Anywhere else, including the default
`:8080`, a CARLOS socket and a loopback address outside `rastrillo dev`,
the body is replaced with a note that it was not shown, and the link
cannot be used. Never set `RASTRILLO_DEV` on a deployed app.

```go
func ListeningOn(address net.Addr)
```

`rastrillo.Serve` calls `ListeningOn` once it has bound, so an app on
`Serve` needs nothing. An app that runs its own server calls it with
its listener's address; without the call, `Logged` never shows text.
Once a process has listened anywhere but loopback, `Logged` withholds
text for good, so a second server on loopback cannot open the first
one's log.

## HTML for one person

A sign-in link, a receipt or an invitation can go out as HTML as well as
text:

```go
type Message struct {
	To, Subject string
	Text        string // the message; required when HTML is set
	HTML        string // the same words, laid out; optional
}

type MessageSender interface {
	Sender
	SendMessage(ctx context.Context, message Message) error
}

func SendMessage(ctx context.Context, sender Sender, message Message) error
```

`SendMessage` sends `Text` and `HTML` as `multipart/alternative`, text
first. Each part is UTF-8 and quoted-printable. Its headers are written
as Submit writes them, on both transports: a `Subject` or display name
that is not ASCII is RFC 2047 encoded, long headers are folded, and a
line break or other control character in `From`, `To` or `Subject` is
refused before anything is sent. `To` is a bare address. There is no
`Message-Id`; the relay adds one if it adds any. With no `HTML`, it
sends exactly what `Send` does. `HTML` without `Text` is refused.

The text is the message, and the HTML is the same message laid out. So
a `Sender` that only implements `Send`, such as a wrapper you wrote,
gets the text rather than an error, and `Logged` logs the text alone.
Both senders in this package implement `MessageSender`. If you wrap
one and want the HTML to reach it, implement `SendMessage` and pass it
through.

Build the HTML with Fiesta's transactional email layout:

```go
type Brand struct {
	Name    string // your name at the top, and the logo's alt text
	LogoURL string // https; drawn 32px tall in place of Name
	Accent  string // the button's colour, #rgb or #rrggbb
	Footer  string // one line under the message: why it was sent
}

type Content struct {
	Lang, Dir     string   // <html lang dir>; "en" and ltr by default
	Preheader     string   // the line an inbox shows after the subject
	Heading       string   // required
	Before, After []string // paragraphs above and below the button
	Button, Link  string   // the button's label and where it goes
}

func Transactional(brand Brand, content Content) (string, error)
```

```go
link := "https://app.example.com/invite/abc"
text := "Ana invited you to Docs.\n\n" + link + "\n\nThe invitation lasts a week."
html, err := mail.Transactional(
	mail.Brand{Name: "Docs", Footer: "Ana invited you to Docs."},
	mail.Content{
		Heading: "Join Docs",
		Before:  []string{"Ana invited you to Docs."},
		Button:  "Join Docs",
		Link:    link,
		After:   []string{"The invitation lasts a week."},
	})
if err != nil {
	return err
}
err = mail.SendMessage(ctx, sender, mail.Message{
	To: address, Subject: "Join Docs", Text: text, HTML: html,
})
```

Give the HTML the words of the text: a reader sees whichever part their
client shows. The button is drawn when `Button` and `Link` are both
set, and `Link` is printed under it for a client that drops the button.

Every field is plain text, escaped where it lands, so markup in it is
shown as written. A `Link` that is not http, https, mailto or relative
becomes `#ZgotmplZ`, a link to nowhere. `Accent` is used only when the
button's white words on it have a contrast ratio of at least 4.5:1;
any other value keeps Fiesta's blue. `Transactional` returns an error
for an empty `Heading`, for a `LogoURL` that is not an absolute https
address, and for a `LogoURL` without a `Name`, which the layout would
leave out. It cannot check the logo's shape: keep the image no wider
than 6.25 times its height, or classic Outlook draws it past the
column.

For newsletters, see [HTML on list mail](#html-on-list-mail).

`Transactional` links Fiesta's embedded files into your program. An
app that imports `ui` already has them: a program that imports `mail`
and `ui` grew by 45 KB. A program that imports only `mail` grew from
7.7 MB to 10.6 MB.

## Mail to a list

A magic link needs nothing beyond From, To and Subject. Anything sent to
more than one person needs more than that, so there is a second method:

```go
type ListMessage struct {
	To, Subject, Body string
	ListID            string // announce.example.com
	Unsubscribe       string // https URL
	MessageID         string // id@example.com
	ReplyTo           string
	HTML              string // optional HTML version of Body
}

func SendList(ctx context.Context, s Sender, m ListMessage) error
```

`Unsubscribe` is the one that matters most. It emits `List-Unsubscribe`
together with the `List-Unsubscribe-Post` that makes it RFC 8058
one-click, and that pair is the difference between a reader leaving your
list and a reader pressing "report spam" — which damages the sending
domain for every other app on it. Gmail and Yahoo require it above 5,000
messages a day and reward it well below that. It must be an `https` URL,
because one-click is defined over an HTTPS POST; a `mailto:` would give
you a header pair that looks compliant and isn't.

`ListID` lets a reader file your mail into a folder and lets a provider
see successive mailings as one stream. `MessageID` makes a retried
delivery recognisably the same message rather than a second one. Both
take angle brackets or not, as you prefer.

The fields are a closed set on purpose. A `map[string]string` of headers
would hand callers a second `From` and a `Bcc`, and would turn the
injection guard from a property of this package into something every
caller has to remember. If you need a header that isn't here, add it
here.

One thing this can't check: your relay has to DKIM-sign the two
unsubscribe headers, or providers won't honour the one-click.

`SMTP`, `Submit` and `Logged` implement `ListSender`. If you wrap a
`Sender`, implement `SendList` and forward the whole `ListMessage`.
If the wrapper only implements `Send`, `mail.SendList` returns an
error because `Send` would drop the unsubscribe headers.

### HTML on list mail

Set `HTML` to send a formatted newsletter. `SendList` sends one
`multipart/alternative` message with the list headers. It sends
`Body` as `text/plain` first and `HTML` as `text/html` second.
Both parts use quoted-printable encoding. Without `HTML`, `SendList`
sends exactly what it sent before.

Put the plain-text version in `Body` for text-only clients. Prepare
the HTML in your app. `SendList` does not sanitise it. Use UTF-8 for
both versions and include the unsubscribe link in each.

With `HTML`, SMTP and Submit require these header values:

- Use a bare ASCII address for `To`, such as `who@example.com`, with
  no display name.
- Use ASCII mailboxes for the sender's `From` address and for
  `ReplyTo`. Their display names can contain Unicode.
- Use ASCII for `ListID`, `MessageID` and the HTTPS URL in `Unsubscribe`.

Without `HTML`, SMTP passes `To` unchanged to the relay, so a UTF-8
address such as `josé@example.com` may work. With `HTML`, `To` must be
a bare ASCII address with no display name.

Non-ASCII subjects and display names use RFC 2047 encoding, folded
into lines of 76 characters or fewer. An address after an encoded
name stays on that line if it fits; otherwise, the whole address
moves to the next line. You do not need to shorten an ordinary email
address to fit beside a name.

With `HTML`, `SendList` returns an error if `Body` is empty or the
sender is not configured. This includes `Logged`.

A wrapper may drop `HTML` if it rebuilds `ListMessage` using only the
fields it knows. To preserve HTML, implement `ListHTMLSender`.

```go
type ListHTMLSender interface {
	ListSender
	SendsListHTML() bool
}

func SendsListHTML(s Sender) bool
```

`SMTP` and `Submit` support HTML list mail. `SendList` returns an
error if the sender does not implement `SendsListHTML` or its method
returns `false`. In your wrapper, have `SendsListHTML` return
`mail.SendsListHTML` for the wrapped sender.

```go
func (ledger ledgerSender) SendsListHTML() bool {
	return mail.SendsListHTML(ledger.inner)
}
```

To decide whether to build HTML at all, call `SendsListHTML(sender)`
before the mailing run.

## Before a mailing run

```go
func IsConfigured(s Sender) bool
```

Check `IsConfigured` before you start a mailing. For plain list mail,
`Logged` can return `nil` and write the subscriber's address to the log
even though the message never went out.

```go
if !mail.IsConfigured(sender) {
	return errors.New("no relay configured; refusing to run the mailing")
}
```

A `Sender` this package didn't make is assumed to deliver. If yours
wraps another, implement `Deliverer` and forward `Delivers() bool`, or
`IsConfigured` stops seeing through it.
