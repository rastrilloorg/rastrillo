package opsgen

import (
	"fmt"
	"strings"
)

func typeImports(resource resource) string {
	standard := []string{"context", "database/sql", "encoding/json", "errors"}
	var modules []string
	if resource.inputMoney() {
		standard = append(standard, "fmt")
		modules = append(modules, "currency")
	}
	if resource.requiredText() {
		standard = append(standard, "strings")
	}
	modules = append(modules, "op")
	if len(resource.Editors) > 0 {
		modules = append(modules, "rte")
	}
	return imports(standard, modules, &resource)
}

const editorComment = "%s is what %s allows and how it is stored. " +
	"Create and Update store what its Normalize returns, which reads " +
	"an API value as the format's own markup; the form parses with " +
	"its NormalizeFor first, which reads text typed without the " +
	"editor as text, and hands it to rte-field; a page shows the " +
	"stored value through its Render."

// editors declares each richtext field's rte.Field, the one value that
// says what the field allows and how it is stored. It is here, in the
// file that stays when a hand-written create.go or update.go replaces
// the generated one, because everything reads it: both operations
// normalise through it, the form actions parse with it, the form
// template hands it to rte-field, and a page that shows the value reads
// it with Render or Text. Change the field here and all of them follow.
func editors(resource resource) string {
	var output strings.Builder
	for _, editor := range resource.Editors {
		doc := fmt.Sprintf(editorComment, editor.Var, editor.Field)
		output.WriteString(comment(doc))
		fmt.Fprintf(&output, "var %s = %s\n\n", editor.Var, editor.Value)
	}
	return output.String()
}

// required is the emptiness test behind f's required check. A richtext
// value is markup, so it asks the editor what it would store: Create and
// Update store Normalize's answer, and Normalize stores "" for exactly the
// values with nothing to show ("<p></p>", a lone direction mark) and keeps
// one holding only an atom. Asking Text instead disagreed both ways: an
// atom whose words are empty failed, and a format character, which
// TrimSpace leaves, passed and was then stored as "".
func required(field field) string {
	if field.Editor != "" {
		return fmt.Sprintf(`%s.Normalize(in.%s.Value) == ""`,
			field.Editor, field.Name)
	}
	return fmt.Sprintf("strings.TrimSpace(in.%s.Value) == \"\"", field.Name)
}
