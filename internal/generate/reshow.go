package generate

// reshowCall shows a refused form again. 422 and not 400, as
// action.RefusedShowing answers: the request was read, and its fields are
// what needs changing.
const reshowCall = "view.Render(ctx, w, %q, " +
	"http.StatusUnprocessableEntity, formView{\n"

// mergeParseErrors folds the door's own parse errors over the
// operation's map. The parse error wins on a field: it names what was
// typed (not an amount, a stale currency), where the operation can
// only say the field is missing.
const mergeParseErrors = "for k, v := range p.Errors() {\nerrs[k] = v\n}\n"
