package auth

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/keymaildev/signin"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/mail"
)

// verifyPath is where an emailed sign-in link points.
const verifyPath = "/auth/verify"

// signinButton is the catalogue key of the email's button: the words
// of the button on the page the link opens, in the reader's locale.
const signinButton = "rastrillo.ui.signin_confirm_submit"

// englishButton is the button's words for a request with no locale.
var englishButton = sync.OnceValue(func() string {
	return rastrillo.BaseCatalog()[signinButton]
})

// DefaultBody is the magic-link email when Config.Body is nil. It
// replaces keymaildev/signin's own default, which says the link "expires
// shortly": every sign-in page in front of it says how long, and the
// email has to agree with them.
func DefaultBody(link string) string {
	return "Open this link to sign in:\n\n" + link +
		"\n\nIt works once and expires in " +
		strconv.Itoa(int(LinkTTL/time.Minute)) + " minutes. If you " +
		"didn’t ask for it, you can ignore this email."
}

// mailDefaults fills in the sign-in mail's Subject and Body, and refuses
// a Brand the layout cannot draw here, at New, rather than when the
// first person asks for a link.
func mailDefaults(cfg *Config) error {
	if cfg.Subject == "" {
		cfg.Subject = "Your sign-in link"
	}
	if cfg.Body == nil {
		cfg.Body = DefaultBody
	}
	if cfg.Brand == nil {
		return nil
	}
	// Every sign-in reads the Brand checked here, from a copy only auth
	// holds: the caller's may change after New, unchecked, and while a
	// sign-in reads it. Brand's fields are all strings, so a value copy
	// shares nothing.
	brand := *cfg.Brand
	cfg.Brand = &brand
	_, err := mail.Transactional(brand, mail.Content{Heading: cfg.Subject})
	if err != nil {
		return fmt.Errorf("rastrillo/auth: Config.Brand: %w", err)
	}
	return nil
}

// begin is Begin's and SendLink's one call into signin: on the shared
// Flow, or with Brand set, on a Flow of this call's own.
func (auth *Auth) begin(
	ctx context.Context, address, clientIP string, method signin.Method,
) (signin.Next, error) {
	flow := auth.flow
	if auth.cfg.Brand != nil {
		flow = auth.brandedFlow()
	}
	return flow.Begin(ctx, address, clientIP, method)
}

// brandedFlow is a Flow for one Begin, built field by field from the
// shared one, never copied whole: a Flow holds a sync.Once. Every
// dependency is the shared one's, the limiter above all, so no budget
// starts afresh. Only Body and Mailer are its own: signin calls Body
// with the link and then Mailer with Body's text, so Body notes the link
// in this call's own variable and Mailer reads it there, and two
// sign-ins at once never see each other's.
func (auth *Auth) brandedFlow() *signin.Flow {
	shared, link := auth.flow, ""
	branded := brandedMail{next: auth.cfg.Mailer, brand: *auth.cfg.Brand}
	return &signin.Flow{
		Classifier: shared.Classifier, Keymail: shared.Keymail,
		Links: shared.Links, Limiter: shared.Limiter, Key: shared.Key,
		Origin: shared.Origin, LinkPath: shared.LinkPath,
		LinkTTL: shared.LinkTTL, PendingTTL: shared.PendingTTL,
		IPBudget: shared.IPBudget, AddressBudget: shared.AddressBudget,
		Now: shared.Now, Subject: shared.Subject,
		Body: func(given string) string {
			link = given
			return shared.Body(given)
		},
		Mailer: mailerFunc(func(
			ctx context.Context, to, subject, body string,
		) error {
			return branded.send(ctx, to, subject, body, link)
		}),
	}
}

// mailerFunc is a signin.Mailer as a function.
type mailerFunc func(ctx context.Context, to, subject, body string) error

func (send mailerFunc) Send(
	ctx context.Context, to, subject, body string,
) error {
	return send(ctx, to, subject, body)
}

// brandedMail sends the sign-in mail as Body's text and the same words
// as HTML, with a button to the link Body was given.
type brandedMail struct {
	next  mail.Sender
	brand mail.Brand
}

func (branded brandedMail) send(
	ctx context.Context, to, subject, body, link string,
) error {
	if !showsLink(body, link) {
		link = ""
	}
	content := signinContent(subject, body, link)
	speak(ctx, &content)
	html, err := mail.Transactional(branded.brand, content)
	if err != nil {
		return err
	}
	return mail.SendMessage(ctx, branded.next, mail.Message{
		To: to, Subject: subject, Text: body, HTML: html,
	})
}

// speak words the button in the request's locale and gives the document
// its language and direction. ctx is the request's, which carries the
// locale rastrillo's middleware chose; without one, the button is
// English and the language unset, which the layout reads as English.
func speak(ctx context.Context, content *mail.Content) {
	request := new(http.Request).WithContext(ctx)
	if content.Link != "" {
		content.Button = englishButton()
		if word := rastrillo.T(request, signinButton); word != signinButton {
			content.Button = word
		}
	}
	if locale := rastrillo.LocaleFrom(request); locale != "" {
		content.Lang, content.Dir = locale, rastrillo.Dir(locale)
	}
}

// showsLink is whether text shows link standing alone at least once: at
// the start or after white space or an opening mark no URL holds, and
// at the end or before white space or a closing mark no URL holds. Any
// other neighbour, sentence punctuation included, could be part of the
// URL the text's reader follows, and a button that might go somewhere
// else than the text is worse than none.
func showsLink(text, link string) bool {
	if link == "" {
		return false
	}
	for start := 0; ; {
		index := strings.Index(text[start:], link)
		if index < 0 {
			return false
		}
		before := text[:start+index]
		after := text[start+index+len(link):]
		if standsAlone(lastRune(before), "<\"[{“‘«‹") &&
			standsAlone(firstRune(after), ">\"]}”’»›") {
			return true
		}
		start += index + 1
	}
}

// standsAlone is whether char, beside a link, ends it: no character at
// all (-1), white space, or one of marks.
func standsAlone(char rune, marks string) bool {
	return char < 0 || unicode.IsSpace(char) || strings.ContainsRune(marks,
		char)
}

// lastRune is text's last character, or -1 when there is none.
func lastRune(text string) rune {
	if char, size := utf8.DecodeLastRuneInString(text); size > 0 {
		return char
	}
	return -1
}

// firstRune is text's first character, or -1 when there is none.
func firstRune(text string) rune {
	if char, size := utf8.DecodeRuneInString(text); size > 0 {
		return char
	}
	return -1
}

// signinContent lays body out around link: its paragraphs, split at
// blank lines, with the link's button after the paragraph that is the
// link alone, standing in for it, or after the last paragraph when the
// link sits inside a sentence. The words are body's own, so the HTML
// says what the text says. A single line break inside a paragraph is
// not kept: Body is expected to be prose in paragraphs.
func signinContent(subject, body, link string) mail.Content {
	content := mail.Content{Heading: subject, Link: link}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	paragraphs := &content.Before
	for _, paragraph := range strings.Split(body, "\n\n") {
		paragraph = strings.TrimSpace(paragraph)
		switch {
		case paragraph == "":
		case link != "" && paragraph == link && paragraphs != &content.After:
			paragraphs = &content.After
		default:
			*paragraphs = append(*paragraphs, paragraph)
		}
	}
	return content
}
