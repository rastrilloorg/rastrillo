package generate

import (
	"fmt"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/generate/shape"
)

const contractEditor = "       Editor          method, " +
	"required for richtext fields:\n" +
	"                       (.Editor \"Name\") is the field's " +
	"rte.Field from\n" +
	"                       the operations package, the one the server\n" +
	"                       normalises through; an unknown name is an\n" +
	"                       error\n"

func fieldContract(resource rastrillo.Resource) string {
	var contract string
	if resource.HasMoney() {
		contract += contractMoney
	}
	if len(shape.Editors(resource)) > 0 {
		contract += contractEditor
	}
	return contract
}

// Resolve messages here so callers of the partials can still supply
// finished sentences. Use index for a missing error to give Tf an empty
// string instead of the invalid reflect.Value a field lookup would give.
func formField(resource rastrillo.Resource, field rastrillo.Field) string {
	required := ""
	if field.Required {
		required = " \"Required\" true"
	}
	value := ".Fields." + field.Name
	switch field.Kind {
	case rastrillo.Money:
		// A refusal must keep the original locale, currency and seed.
		amount := fmt.Sprintf("(index .Money %q)", field.Name)
		value = amount + `.Value "Locale" ` + amount + `.Locale "Currency" ` +
			amount + `.Currency "Seed" ` + amount + ".Seed"
	case rastrillo.RichText:
		// A missing editor must fail the render. A map's zero value
		// would quietly select HTML for a Markdown field.
		value += fmt.Sprintf(` "Editor" (.Editor %q)`, field.Name)
	}
	const call = `{{template %q dict "Name" %q "Label" (T %q) "Value" %s ` +
		`"Error" (Tf (index .Errors %q) (index .ErrorArgs %q))%s}}` + "\n"
	key := resourceKey(resource.Name, "field."+sqlName(field.Name))
	return fmt.Sprintf(call, fieldPartial(field.Kind), field.Name, key,
		value, field.Name, field.Name, required)
}
