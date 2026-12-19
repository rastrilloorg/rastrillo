package auth

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/mail"
)

// htmlMailer is a Sender that also sends HTML, as the SMTP and submit
// senders do, and records which of the two it was asked for.
type htmlMailer struct {
	mutex    sync.Mutex
	sends    []string // subject + "\n" + body, per Send
	messages []mail.Message
}

func (mailer *htmlMailer) Send(
	_ context.Context, _, subject, body string,
) error {
	mailer.mutex.Lock()
	defer mailer.mutex.Unlock()
	mailer.sends = append(mailer.sends, subject+"\n"+body)
	return nil
}

func (mailer *htmlMailer) SendMessage(
	_ context.Context, message mail.Message,
) error {
	mailer.mutex.Lock()
	defer mailer.mutex.Unlock()
	mailer.messages = append(mailer.messages, message)
	return nil
}

// newMailerAuth is newTestAuth with mailer as Config.Mailer and brand
// as Config.Brand.
func newMailerAuth(
	t *testing.T, mailer mail.Sender, brand *mail.Brand,
	change func(*Config),
) *Auth {
	t.Helper()
	authority, _ := newTestAuth(t, func(config *Config) {
		config.Mailer, config.Brand = mailer, brand
		if change != nil {
			change(config)
		}
	})
	return authority
}

// Unbranded, the sign-in mail is exactly what it was: subject and body
// through Send, with no HTML, even to a Sender that could send it.
func TestAnUnbrandedSigninMailIsUnchanged(t *testing.T) {
	mailer := &htmlMailer{}
	beginSignin(t, newMailerAuth(t, mailer, nil, nil), "person@example.com")
	if len(mailer.messages) != 0 {
		t.Fatalf("an unbranded sign-in sent HTML: %+v", mailer.messages)
	}
	if len(mailer.sends) != 1 {
		t.Fatalf("sends = %d, want 1", len(mailer.sends))
	}
	golden := "Your sign-in link\n" +
		"Open this link to sign in:\n\n" +
		"LINK\n\n" +
		"It works once and expires in 15 minutes. If you didn’t ask " +
		"for it, you can ignore this email."
	got := linkRE.ReplaceAllString(mailer.sends[0], "LINK")
	if got != golden {
		t.Errorf("sign-in mail\n%q\nwant\n%q", got, golden)
	}
}

// brandedMessage begins a sign-in with brand and returns the one
// Message sent, and its link.
func brandedMessage(
	t *testing.T, brand mail.Brand, change func(*Config),
) (mail.Message, string) {
	t.Helper()
	mailer := &htmlMailer{}
	beginSignin(t, newMailerAuth(t, mailer, &brand, change),
		"person@example.com")
	if len(mailer.sends) != 0 || len(mailer.messages) != 1 {
		t.Fatalf("sends %d, messages %d; want one Message",
			len(mailer.sends), len(mailer.messages))
	}
	message := mailer.messages[0]
	link := linkRE.FindString(message.Text)
	if link == "" {
		t.Fatalf("no link in the text %q", message.Text)
	}
	return message, link
}

// Branded, the text is the unbranded body to the byte, and the HTML
// holds the same words: the subject as its heading, every paragraph of
// the text, a button to the link and the link printed under it.
func TestABrandedSigninMailSendsTheSameWordsAsHTML(t *testing.T) {
	message, link := brandedMessage(t, mail.Brand{
		Name: "Docs", Footer: "You asked to sign in to Docs.",
	}, nil)
	if message.To != "person@example.com" ||
		message.Subject != "Your sign-in link" {
		t.Errorf("message to %q about %q", message.To, message.Subject)
	}
	if message.Text != DefaultBody(link) {
		t.Errorf("text %q, want DefaultBody", message.Text)
	}
	order := []string{
		">Docs</p>",
		">Your sign-in link</h1>",
		">Open this link to sign in:</p>",
		`<a href="` + link + `"`,
		">Sign in</a>",
		">" + link + "</a>",
		">" + html.EscapeString("It works once and expires in 15 "+
			"minutes. If you didn’t ask for it, you can ignore this "+
			"email.") + "</p>",
		">You asked to sign in to Docs.</p>",
	}
	rest := message.HTML
	for _, want := range order {
		index := strings.Index(rest, want)
		if index < 0 {
			t.Fatalf("missing %q, or out of order, in:\n%s", want,
				message.HTML)
		}
		rest = rest[index+len(want):]
	}
}

// An app's own Body is laid out the same way. A link inside a sentence
// stays in its sentence, and the button and the printed link follow.
func TestABrandedMailLaysOutTheAppsOwnBody(t *testing.T) {
	message, link := brandedMessage(t, mail.Brand{Name: "Docs"},
		func(config *Config) {
			config.Subject = "Sign in to Docs"
			config.Body = func(link string) string {
				return "Sign in to Docs: " + link + "\n\nSee you <soon>."
			}
		})
	for _, want := range []string{
		">Sign in to Docs</h1>",
		">Sign in to Docs: " + link + "</p>",
		`<a href="` + link + `"`,
		">See you &lt;soon&gt;.</p>",
	} {
		if !strings.Contains(message.HTML, want) {
			t.Errorf("missing %q in:\n%s", want, message.HTML)
		}
	}
}

// A Sender that knows only Send is handed the text, so setting Brand
// never stops a sign-in mail from going out.
func TestABrandedMailToASendOnlyMailerIsTheText(t *testing.T) {
	authority, mailer := newTestAuth(t, func(config *Config) {
		config.Brand = &mail.Brand{Name: "Docs"}
	})
	beginSignin(t, authority, "person@example.com")
	link := linkRE.FindString(mailer.sentBody())
	if link == "" || mailer.sentBody() != DefaultBody(link) {
		t.Errorf("body %q, want DefaultBody", mailer.sentBody())
	}
}

// SendLink is the same letter, so it is branded too.
func TestSendLinkSendsTheBrandedMail(t *testing.T) {
	mailer := &htmlMailer{}
	authority := newMailerAuth(t, mailer, &mail.Brand{Name: "Docs"}, nil)
	if err := authority.SendLink(context.Background(),
		"person@example.com", "relay"); err != nil {
		t.Fatalf("SendLink: %v", err)
	}
	if len(mailer.messages) != 1 || mailer.messages[0].HTML == "" {
		t.Fatalf("SendLink sent %d messages, want one with HTML",
			len(mailer.messages))
	}
}

// A Brand the layout cannot draw stops the app at boot, not at the
// first person who asks for a link.
func TestNewRefusesABrandItCannotDraw(t *testing.T) {
	config := Config{
		DB: newTestAuthDB(t), Origin: "http://app.test",
		InstanceKey: "k", ProofOff: true, Mailer: &htmlMailer{},
		Brand: &mail.Brand{Name: "Docs", LogoURL: "http://app.test/l.png"},
	}
	if _, err := New(config); err == nil ||
		!strings.Contains(err.Error(), "Brand") {
		t.Fatalf("New: %v, want a refusal naming Brand", err)
	}
}

// The button goes only where the text's link goes. A Body that changes
// the link, leaves it out, or shows another link of the same shape
// gets no button, or the real one, and its text untouched.
func TestABrandedMailButtonIsTheLinkTheTextShows(t *testing.T) {
	cases := map[string]struct {
		body   func(link string) string
		button bool
	}{
		"a link with more added": {func(link string) string {
			return "Open " + link + "&lang=es to sign in."
		}, false},
		"no link at all": {func(string) string {
			return "Ask your admin for a link."
		}, false},
		"an older link first": {func(link string) string {
			return "Not this: http://app.test/auth/verify?token=OLD\n\n" +
				"This one: " + link + "\n"
		}, true},
	}
	for name, example := range cases {
		mailer := &htmlMailer{}
		authority := newMailerAuth(t, mailer, &mail.Brand{Name: "Docs"},
			func(config *Config) { config.Body = example.body })
		beginSignin(t, authority, "person@example.com")
		if len(mailer.messages) != 1 {
			t.Fatalf("%s: %d messages", name, len(mailer.messages))
		}
		message := mailer.messages[0]
		link := linkRE.FindString(strings.ReplaceAll(message.Text,
			"token=OLD", ""))
		if example.button {
			if !strings.Contains(message.HTML, `<a href="`+link+`"`) ||
				strings.Contains(message.HTML, `href="http://app.test/`+
					`auth/verify?token=OLD"`) {
				t.Errorf("%s: the button is not the real link:\n%s", name,
					message.HTML)
			}
		} else if strings.Contains(message.HTML, ">Sign in</a>") {
			t.Errorf("%s: a button the text does not offer:\n%s", name,
				message.HTML)
		}
		if strings.Contains(message.Text, "\x00") {
			t.Errorf("%s: the text carries a marker: %q", name, message.Text)
		}
	}
}

// Sign-ins at once are independent: each message's button is its own
// text's link.
func TestConcurrentBrandedSigninsKeepTheirOwnLinks(t *testing.T) {
	mailer := &htmlMailer{}
	authority := newMailerAuth(t, mailer, &mail.Brand{Name: "Docs"}, nil)
	var group sync.WaitGroup
	for index := range 10 {
		group.Add(1)
		go func() {
			defer group.Done()
			beginSignin(t, authority, fmt.Sprintf("p%d@example.com", index))
		}()
	}
	group.Wait()
	seen := map[string]bool{}
	for _, message := range mailer.messages {
		link := linkRE.FindString(message.Text)
		if link == "" || seen[link] ||
			!strings.Contains(message.HTML, `<a href="`+link+`"`) {
			t.Errorf("message to %s: link %q, HTML\n%s", message.To, link,
				message.HTML)
		}
		seen[link] = true
	}
	if len(seen) != 10 {
		t.Errorf("%d distinct links, want 10", len(seen))
	}
}

// The button's words and the document's language and direction are the
// request's locale, so an app writing its mail in Spanish or Arabic
// gets no English button and no left-to-right Arabic.
func TestABrandedMailSpeaksTheRequestsLocale(t *testing.T) {
	cases := []struct{ locale, label, dir, body string }{
		{"es", "Iniciar sesión", "ltr", "Abre este enlace:"},
		{"ar", "تسجيل الدخول", "rtl", "افتح هذا الرابط:"},
	}
	for _, example := range cases {
		mailer := &htmlMailer{}
		authority := newMailerAuth(t, mailer, &mail.Brand{Name: "Docs"},
			func(config *Config) {
				config.Body = func(link string) string {
					return example.body + "\n\n" + link
				}
			})
		locales, err := rastrillo.NewLocales([]string{example.locale},
			example.locale, rastrillo.BaseCatalog(), nil)
		if err != nil {
			t.Fatal(err)
		}
		beginSigninThrough(t, locales.Middleware(
			http.HandlerFunc(authority.Begin)), "person@example.com")
		if len(mailer.messages) != 1 {
			t.Fatalf("%s: %d messages", example.locale, len(mailer.messages))
		}
		html := mailer.messages[0].HTML
		for _, want := range []string{
			`<html lang="` + example.locale + `" dir="` + example.dir + `">`,
			">" + example.label + "</a>",
			">" + example.body + "</p>",
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: missing %q in:\n%s", example.locale, want, html)
			}
		}
	}
}

// beginSigninThrough is beginSignin through handler, a Begin behind the
// app's middleware.
func beginSigninThrough(t *testing.T, handler http.Handler, address string) {
	t.Helper()
	form := url.Values{"address": {address}, "force": {"1"}}
	request := httptest.NewRequest("POST", "http://app.test/signin",
		strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	handler.ServeHTTP(httptest.NewRecorder(), request)
}

// The text is whatever Body wrote, byte for byte, whatever it holds: a
// NUL, the marker an earlier version framed the link with, or bytes
// that are not UTF-8.
func TestABrandedMailDeliversAnyBodyExactly(t *testing.T) {
	for name, extra := range map[string]string{
		"a NUL":            "a\x00b",
		"the old marker":   "\x00rastrillo/auth/link\x00",
		"bytes not UTF-8":  "\xff\xfe\x80",
		"a marker first":   "\x00rastrillo/auth/link\x00http://x/",
		"the link, marked": "\x00rastrillo/auth/link\x00LINK",
	} {
		var written string
		message, link := brandedMessage(t, mail.Brand{Name: "Docs"},
			func(config *Config) {
				config.Body = func(link string) string {
					written = strings.ReplaceAll(extra, "LINK", link) +
						"\n\n" + link + "\n\n" + extra
					return written
				}
			})
		if message.Text != written {
			t.Errorf("%s: text\n%q\nwant\n%q", name, message.Text, written)
		}
		if !strings.Contains(message.HTML, `<a href="`+link+`"`) {
			t.Errorf("%s: no button to the link:\n%s", name, message.HTML)
		}
	}
}

// The button is drawn only when the link stands alone in the text:
// after it, nothing, white space, or a closing mark no URL can hold.
// Anything a URL could go on with, sentence punctuation included, may
// be part of where the text's link goes, so it gets no button.
func TestTheButtonNeedsTheLinkToStandAlone(t *testing.T) {
	const link = "https://app.example/auth/verify?token=abc_-9"
	for text, want := range map[string]bool{
		link: true, link + "\n": true, link + " next": true,
		"\t" + link: true, "<" + link + ">": true, `"` + link + `"`: true,
		"[" + link + "]": true, "“" + link + "”": true,
		"«" + link + "»": true, "{" + link + "}": true,
		link + ".": false, link + ",": false, link + ";": false,
		link + ":": false, link + "!": false, link + "?": false,
		link + ")": false, link + "'": false, link + "/": false,
		link + "#top": false, link + "&lang=es": false, link + "x": false,
		link + "%20": false, link + "=": false, "x" + link: false,
		"(" + link + " ": false, ":" + link: false, "": false,
		"see " + link + ". Or " + link: true,
	} {
		if got := showsLink(text, link); got != want {
			t.Errorf("showsLink(%q) = %v, want %v", text, got, want)
		}
	}
}

// A branded Begin runs on a Flow of its own, built from the shared
// one's every dependency, so the limiter, link store and blind wiring
// are the same ones and no budget starts afresh. A field signin adds
// later fails this until it is carried over too.
func TestABrandedFlowSharesEveryDependency(t *testing.T) {
	authority := newMailerAuth(t, &htmlMailer{}, &mail.Brand{Name: "D"},
		nil)
	shared, own := reflect.ValueOf(authority.flow).Elem(),
		reflect.ValueOf(authority.brandedFlow()).Elem()
	for index := range shared.NumField() {
		field := shared.Type().Field(index)
		if !field.IsExported() || field.Name == "Body" ||
			field.Name == "Mailer" {
			continue
		}
		if !sameValue(shared.Field(index), own.Field(index)) {
			t.Errorf("Flow.%s is not carried over", field.Name)
		}
	}
	if authority.flow.Limiter == nil {
		t.Error("the shared Flow has no Limiter; each branded flow " +
			"would build its own, and every budget would start afresh")
	}
}

// sameValue compares two fields, functions by their code pointer.
func sameValue(left, right reflect.Value) bool {
	if left.Kind() == reflect.Func {
		return left.Pointer() == right.Pointer()
	}
	return reflect.DeepEqual(left.Interface(), right.Interface())
}

// New keeps its own copy of the Brand it checked: changing the caller's
// afterwards, even while sign-ins run, changes no mail and races with
// nothing.
func TestABrandChangedAfterNewChangesNoMail(t *testing.T) {
	brand := &mail.Brand{Name: "Docs"}
	mailer := &htmlMailer{}
	authority := newMailerAuth(t, mailer, brand, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := range 50 {
			brand.Name = fmt.Sprintf("Changed %d", index)
			brand.LogoURL = "http://app.test/not-https.png"
		}
	}()
	for index := range 3 {
		beginSignin(t, authority, fmt.Sprintf("p%d@example.com", index))
	}
	<-done
	beginSignin(t, authority, "last@example.com")
	if len(mailer.messages) != 4 {
		t.Fatalf("%d messages, want 4", len(mailer.messages))
	}
	for _, message := range mailer.messages {
		if !strings.Contains(message.HTML, ">Docs</p>") ||
			strings.Contains(message.HTML, "Changed") ||
			strings.Contains(message.HTML, "not-https") {
			t.Errorf("mail to %s does not use the Brand New checked:\n%s",
				message.To, message.HTML)
		}
	}
}
