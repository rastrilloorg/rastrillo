package rastrillo

import "fmt"

// FormatMarkdown selects Markdown storage for a RichText field.
// With no format specified the field stores HTML.
const FormatMarkdown = "markdown"

// Validate each declaration before comparing them. This way an unknown
// kind is reported at its source, even if it also conflicts with a column.
func (resource *Resource) checkKinds() error {
	for _, column := range resource.List.Columns {
		err := checkKind(column.Field, column.Kind, column.Format)
		if err != nil {
			return err
		}
	}
	form := resource.Form
	for _, group := range [][]Field{form.Basics, form.Advanced} {
		for _, field := range group {
			err := checkKind(field.Name, field.Kind, field.Format)
			if err != nil {
				return err
			}
		}
	}
	return resource.checkRichTextDeclarations()
}

// checkKind refuses a kind Validate does not know, and a format on
// anything but richtext: format means nothing to the other kinds, so
// one there is a mistake (most likely a kind left as textarea), and
// naming the field beats letting the format quietly do nothing.
func checkKind(name string, kind Kind, format string) error {
	switch kind {
	case Text, Textarea, Money, RichText:
	default:
		return fmt.Errorf("kind: unknown value %q", kind)
	}
	if format == "" {
		return nil
	}
	if kind != RichText {
		return fmt.Errorf(msgFormatNotRichText, name)
	}
	if format != FormatMarkdown {
		return fmt.Errorf("format: unknown value %q", format)
	}
	return nil
}

// checkRichTextDeclarations refuses a field declared both as a list
// column and as a form field where only one of them says richtext, or
// the two name different formats. The generator takes the first
// declaration as the column, so the store and the form would disagree
// about what the column holds, and the form would refer to an editor
// the operations never declared.
func (resource *Resource) checkRichTextDeclarations() error {
	type decl struct {
		kind   Kind
		format string
	}
	first := map[string]decl{}
	check := func(name string, declaration decl) error {
		key := identSQLName(name)
		prev, ok := first[key]
		if !ok {
			first[key] = declaration
			return nil
		}
		if prev != declaration &&
			(prev.kind == RichText || declaration.kind == RichText) {
			return fmt.Errorf(msgRichTextTwoWays, name)
		}
		return nil
	}
	for _, column := range resource.List.Columns {
		spec := decl{column.Kind, column.Format}
		if err := check(column.Field, spec); err != nil {
			return err
		}
	}
	form := resource.Form
	for _, group := range [][]Field{form.Basics, form.Advanced} {
		for _, field := range group {
			spec := decl{field.Kind, field.Format}
			if err := check(field.Name, spec); err != nil {
				return err
			}
		}
	}
	return nil
}

// Reviewed with the rich-text editor (plan, Task 10).
const (
	msgFormatNotRichText = `format: %q is not a richtext field; ` +
		`set kind = "richtext", or remove format`
	msgRichTextTwoWays = `kind: %q is declared as a list column and a form ` +
		`field with different kinds or formats; ` +
		`declare it the same way in both`
)
