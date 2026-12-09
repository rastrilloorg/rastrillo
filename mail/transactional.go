package mail

import (
	"errors"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"sync"

	"amadan.net/rastrillo/fiesta/v2"
)

// Brand is how an app looks at the top and foot of its transactional
// email. Every field is optional.
type Brand struct {
	// Name is the app's name, at the top of the message, and the
	// logo's alt text.
	Name string

	// LogoURL is an absolute https address of a logo, drawn 32px tall
	// in place of Name, which it needs as its alt text. The image must
	// be no wider than 6.25 times its height (200px at 32px tall):
	// classic Outlook draws it at its own proportions, and only its
	// shape keeps it inside the column there. Nothing here can check
	// that.
	LogoURL string

	// Accent is the button's colour, #rgb or #rrggbb. It is used only
	// when the button's white words on it have a contrast ratio of at
	// least 4.5:1; anything else keeps Fiesta's blue.
	Accent string

	// Footer is one line under the message, saying why it was sent.
	Footer string
}

// Content is the words of one transactional email. Heading is required;
// the rest is optional. Every field is plain text, escaped where it
// lands, so markup in it is shown as written.
type Content struct {
	// Lang is the words' language, for <html lang>; "en" when empty.
	// Dir is "rtl" for a language written right to left.
	Lang, Dir string

	// Preheader is the line an inbox shows after the subject, hidden
	// in the message itself.
	Preheader string

	// Heading is the one heading, and the document's title.
	Heading string

	// Before and After are paragraphs above and below the button.
	Before, After []string

	// Button is the button's label, and Link where it goes. The
	// button is drawn when both are set, and Link is printed under it
	// for a client that drops the button or a reader who copies it.
	// A Link that is not http, https, mailto or relative becomes
	// "#ZgotmplZ", a link to nowhere.
	Button, Link string
}

// layout is Fiesta's transactional email layout, parsed once.
var layout = sync.OnceValues(func() (*template.Template, error) {
	return template.New("email").Funcs(fiesta.EmailFuncs()).
		Parse(fiesta.EmailLayout())
})

// Transactional renders content as an HTML email in brand, with
// Fiesta's transactional layout, for Message.HTML. The text part stays
// the message: give the HTML the same words as Message.Text, so a
// reader sees the same message whichever part their client shows.
func Transactional(brand Brand, content Content) (string, error) {
	if strings.TrimSpace(content.Heading) == "" {
		return "", errors.New("rastrillo/mail: Content.Heading is empty; " +
			"the layout needs its one heading, such as the subject")
	}
	if err := brand.checkLogo(); err != nil {
		return "", err
	}
	page, err := layout()
	if err != nil {
		return "", fmt.Errorf("rastrillo/mail: Fiesta's email layout: %w",
			err)
	}
	var html strings.Builder
	err = page.Execute(&html, map[string]any{
		"Lang": content.Lang, "Dir": content.Dir,
		"Preheader": content.Preheader, "Heading": content.Heading,
		"Before": content.Before, "After": content.After,
		"Button": map[string]any{
			"Label": content.Button, "URL": content.Link,
		},
		"Link": content.Link,
		"Brand": map[string]any{
			"Name": brand.Name, "LogoURL": brand.LogoURL,
			"Accent": brand.Accent, "Footer": brand.Footer,
		},
	})
	if err != nil {
		return "", fmt.Errorf("rastrillo/mail: Fiesta's email layout: %w",
			err)
	}
	return html.String(), nil
}

// checkLogo refuses a logo the layout would silently leave out, or one
// a reader's client would fetch in the clear or from the reader's own
// relative address. Fiesta asks its caller to check both; doing it here
// means no app can forget.
func (brand Brand) checkLogo() error {
	if brand.LogoURL == "" {
		return nil
	}
	if brand.Name == "" {
		return errors.New("rastrillo/mail: Brand.LogoURL needs " +
			"Brand.Name, its alt text; without one the logo is not drawn")
	}
	address, err := url.Parse(brand.LogoURL)
	if err != nil || address.Scheme != "https" || address.Host == "" {
		return fmt.Errorf("rastrillo/mail: Brand.LogoURL %q is not an "+
			"absolute https address (want https://example.com/logo.png)",
			brand.LogoURL)
	}
	return nil
}
