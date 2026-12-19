package ui

import (
	"fmt"

	"amadan.net/rastrillo/rastrillo/rte"
)

// A missing Editor would otherwise render an empty toolbar and leave the
// script to guess the storage format. Check declarations before rendering
// so a typo cannot turn existing atoms into text at the next save.
func rteEditor(value any) (rte.Field, error) {
	switch editor := value.(type) {
	case rte.Field:
		return editor, editor.Check()
	case *rte.Field:
		if editor != nil {
			return *editor, editor.Check()
		}
	}
	if value == nil {
		return rte.Field{}, fmt.Errorf("ui: rte-field wants Editor, " +
			"an rte.Field (the zero rte.Field is the full editor storing HTML)")
	}
	return rte.Field{}, fmt.Errorf("ui: rte-field wants Editor to be "+
		"an rte.Field, got %T", value)
}
