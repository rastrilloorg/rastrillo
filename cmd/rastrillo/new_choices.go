package main

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/iconsets"
	"amadan.net/rastrillo/rastrillo/ui"
)

// newChoices are the icon, UX, theme, shell and locale flags resolved
// to what a scaffold writes.
type newChoices struct {
	rendered    iconsets.Rendered
	conventions []byte
	// static is the vendored files, and in drawnChoices the mark's.
	static map[string][]byte
	layout []byte
	code   string
}

// checkChoices refuses a bad icon, delivery, profile, theme, shell or
// locale. runNew calls it for every shape before the shape's Write: an
// unknown choice must fail while the working directory is still clean,
// never halfway through a scaffold, and no shape may forget to.
func checkChoices(options newOpts) error {
	_, err := resolveChoices(options)
	return err
}

// drawnChoices is resolveChoices with the app's mark drawn into static.
// Only a shape's Write calls it: drawing takes longer than every check.
func drawnChoices(options newOpts) (newChoices, error) {
	choices, err := resolveChoices(options)
	if err != nil {
		return newChoices{}, err
	}
	return choices, addMark(choices.static, options.Title)
}

func resolveChoices(options newOpts) (newChoices, error) {
	rendered, err := iconsets.Render(options.IconSet,
		iconsets.Delivery(options.IconDelivery))
	if err != nil {
		return newChoices{}, err
	}
	// The conventions record the RESOLVED choices, not the profile's
	// defaults: the flag wins, and the file says what actually happened.
	conventions, err := conventionsSection(options.UX, options.IconSet,
		options.IconDelivery)
	if err != nil {
		return newChoices{}, err
	}
	// The vendored set — the stylesheets, the chosen theme and the
	// scripts — comes from ui.VendoredAssets, which is the one place
	// that list is written down (ui/vendored.go). The generated
	// vendored_test.go single writes and `rastrillo doctor` read the same
	// function, so a file added to the set reaches the scaffold, the
	// pin and the doctor together rather than one at a time.
	vendored, ok := ui.VendoredAssets(options.Theme)
	if !ok {
		return newChoices{}, fmt.Errorf("unknown theme %q: known themes "+
			"are %s", options.Theme, strings.Join(ui.ThemeNames(), ", "))
	}
	layoutHTML, ok := ui.Layout(options.Shell)
	if !ok {
		return newChoices{}, fmt.Errorf("unknown shell %q: known shells "+
			"are %s", options.Shell, strings.Join(ui.LayoutNames(), ", "))
	}
	layoutHTML = ownBackdrop(layoutHTML, options.Name)
	code, err := newLocale(options.Locale)
	if err != nil {
		return newChoices{}, err
	}
	return newChoices{rendered, conventions, vendored, layoutHTML, code},
		nil
}

// ownBackdrop draws the stage shell's backdrop from the app's name. The
// shell ships one constant seed, so every new app's sign-in page had the
// same picture behind it. Any other shell has no backdrop and is
// returned as it is.
func ownBackdrop(layout []byte, name string) []byte {
	return bytes.Replace(layout, []byte(`{{stageArt "rastrillo"}}`),
		fmt.Appendf(nil, "{{stageArt %q}}", name), 1)
}

// brandSignin is AGENTS.md's line in an app that signs people in.
const brandSignin = "- Before you hand the app over, brand its sign-in " +
	"screen: a backdrop of\n  its own, and a `Pitch` saying what the app " +
	"is for (`skill/signin.md`).\n"

// newLocale is --locale as the code the app starts with. Only a language
// whose framework strings ship: any other fails generate --check on its
// missing catalog before the author writes a line.
func newLocale(locale string) (string, error) {
	code := cmp.Or(locale, "en")
	// A code from before a retag: pt means pt-PT.
	if to, ok := rastrillo.RetagOf(code); ok {
		code = to
	}
	if !slices.Contains(rastrillo.BaseLocales(), code) {
		return "", fmt.Errorf(newLocaleUnsupportedMsg, code,
			strings.Join(rastrillo.BaseLocales(), ", "))
	}
	return code, nil
}
