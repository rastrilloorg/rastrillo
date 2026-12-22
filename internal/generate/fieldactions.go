package generate

import (
	"fmt"
	"strings"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/generate/shape"
)

// editorExpr is richtext field name's rte.Field as an action names
// it: the var the operations package declares (shape.Editors), read
// through the action's import of that package.
func editorExpr(resource rastrillo.Resource, name string) string {
	alias, _ := opsImport(resource, "")
	return alias + "." + shape.EditorVar(resource, name)
}

// rteImport is the import line an action that declares formView adds
// when r has richtext fields: formView's Editor method returns an
// rte.Field.
func rteImport(resource rastrillo.Resource) string {
	if len(shape.Editors(resource)) == 0 {
		return ""
	}
	return "\t\"amadan.net/rastrillo/rastrillo/rte\"\n"
}

// editorMethod is formView's Editor method, or "" for a resource with
// no richtext field.
func editorMethod(resource rastrillo.Resource) string {
	editors := shape.Editors(resource)
	if len(editors) == 0 {
		return ""
	}
	var output strings.Builder
	output.WriteString(`
// Editor is the rte.Field form.html hands rte-field for the richtext
// field name: the one the operations normalise through. An unknown name
// stops the render rather than draw an editor in a format nobody chose.
func (formView) Editor(name string) (rte.Field, error) {
	switch name {
`)
	for _, editor := range editors {
		fmt.Fprintf(&output, "case %q:\nreturn %s, nil\n", editor.Field,
			editorExpr(resource, editor.Field))
	}
	fmt.Fprintf(&output, "}\nreturn rte.Field{}, fmt.Errorf("+
		"\"%s: %%q is not a richtext field\", name)\n}\n", resource.Name)
	return output.String()
}

// parseCall emits the one form.Parse call a POST action opens with —
// the same documented helper a hand-written app uses (form.Field's
// kinds carry the parse/trim/echo rules that used to be stamped here
// as per-field statements). A text field carries no Required: that
// check is the operation's, so both doors refuse the same blank. A
// money field's is moneyField's: edit says whether it reads the
// record's currency and amount or the resource default.
func parseCall(resource rastrillo.Resource, fields []rastrillo.Field,
	edit bool,
) string {
	var output strings.Builder
	output.WriteString("p := form.Parse(r,\n")
	for _, field := range fields {
		if field.Kind == rastrillo.Money {
			output.WriteString(moneyField(field, edit, resource) + ",\n")
			continue
		}
		parts := []string{fmt.Sprintf("Name: %q", field.Name)}
		switch field.Kind {
		case rastrillo.Textarea:
			parts = append(parts, "Kind: form.Textarea")
		case rastrillo.RichText:
			// The marker is request-specific. Check it before Required
			// and before echoing a refused submission.
			normalize := fmt.Sprintf("Normalize: %s.NormalizeFor(r, %q)",
				editorExpr(resource, field.Name), field.Name)
			parts = append(parts, "Kind: form.Textarea", normalize)
		}
		output.WriteString("form.Field{" + strings.Join(parts, ", ") + "},\n")
	}
	output.WriteString(")\n")
	return output.String()
}

// Create and update both inspect operation errors only on a form refusal.
func postImports(canFail bool) string {
	imports := "import (\n"
	if canFail {
		imports += "\t\"errors\"\n"
	}
	return imports + "\t\"fmt\"\n\t\"net/http\"\n\n"
}
