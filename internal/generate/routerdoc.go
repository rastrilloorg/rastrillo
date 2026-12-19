package generate

// routerDoc is Router's comment in every generated router. It starts
// with a newline only to keep this file inside 80 columns.
const routerDoc = `
// Router builds the app's mux. ctxFactory constructs the *rastrillo.Ctx
// a request runs with; see cmd/<app>/main.go. Each request gets a copy
// of what the factory returns, so a factory may hand every request the
// same Ctx. An actor stamped on the request context (rastrillo.WithActor,
// the API tree's doing) lands on Ctx.Actor after the factory runs.
// Failing that, a factory whose Actor names nobody gets the signed-in
// person, or an anonymous actor when nobody is signed in
// (sessions.PageActor), so op.Check sees the subject the scoped store
// filters by, never takes a visitor for the app itself, and the caller
// is attributed even when the factory never thinks about actors.
`
