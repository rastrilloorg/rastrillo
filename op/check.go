package op

import (
	"context"
	"slices"

	rastrillo "amadan.net/rastrillo/rastrillo"
)

// Check is the one authorization point both doors pass through: every
// operation, generated or hand-written, calls it first (spec section 4).
// Ownership is not authorization. A page can sit behind a role check or
// a fresh sign-in that the API never sees, so the question is asked
// here, where the page door and the API door both meet it, rather than
// in middleware only one of them runs.
//
// The order is fixed. The human-only, read-only and no-subject checks
// run before the app's policy so that a policy which allows too much
// cannot hand an agent a human-only operation, a read-only token a
// write, or an anonymous caller a scoped row: those are properties of
// the credential and the operation, not choices an app makes. The
// policy's error comes back unchanged, so a refusal keeps its type for
// errors.As and anything else is a 500.
func Check(ctx context.Context, rc *rastrillo.Ctx, o rastrillo.Operation) error {
	a := rc.Actor
	// First, so a read-only agent is told that no token will do rather
	// than that it needs a writing one, which would not help either.
	if o.HumanOnly != "" && (a.IsToken() || a.Agent != "") {
		return HumanOnly{ID: o.ID}
	}
	// A session carries Write and the app's zero actor carries no
	// Access at all, so only a read-only token is refused here.
	if o.Access == rastrillo.Write && a.Access == rastrillo.Read {
		return Forbidden{Reason: "read-only credential"}
	}
	if o.Scoped && a.Subject == "" {
		return Forbidden{Reason: "no subject"}
	}
	if rc.Authorize != nil {
		return rc.Authorize(ctx, a, o)
	}
	return DefaultPolicy(ctx, a, o)
}

// DefaultPolicy is Check's answer when Ctx.Authorize is nil, exported so
// an app can name it in its own policy and add rules around it.
//
// A scoped operation is allowed: Check has already required a person,
// and the owner filter keeps them to their own rows. An unscoped
// operation has no owner to keep anyone to. It is refused to an
// anonymous caller, reads too, because unscoped tables are often admin
// tables, and to a token, because the page middleware guarding
// them is invisible to the API. The app itself (the zero Actor) and a
// signed-in person keep it. An app that wants more says so in its
// Authorize; PublicReads is the switch that shows a resource to
// visitors.
func DefaultPolicy(ctx context.Context, a rastrillo.Actor, o rastrillo.Operation) error {
	if !o.Scoped && a.Anonymous {
		return Forbidden{Reason: "unscoped operation " + o.ID +
			" is not allowed for anonymous callers"}
	}
	if !o.Scoped && a.IsToken() {
		return Forbidden{Reason: "unscoped operation " + o.ID + " has no Authorize policy for tokens"}
	}
	return nil
}

// PublicReads is the one switch that shows resources with no owner
// scope to visitors who have not signed in, which DefaultPolicy refuses.
// It lets a page caller, anonymous or a person acting directly, read
// each resource it names, and asks policy (DefaultPolicy when nil)
// about everything else: every write, every other resource, every
// token and agent, and the app itself, so a rule policy has for any of
// them still stands.
//
//	Authorize: op.PublicReads(authorize, "ticket_types")
func PublicReads(
	policy func(context.Context, rastrillo.Actor, rastrillo.Operation) error,
	resources ...string,
) func(context.Context, rastrillo.Actor, rastrillo.Operation) error {
	if policy == nil {
		policy = DefaultPolicy
	}
	return func(ctx context.Context, actor rastrillo.Actor,
		operation rastrillo.Operation) error {
		if operation.Access == rastrillo.Read && !operation.Scoped &&
			visitsPages(actor) &&
			slices.Contains(resources, operation.Resource) {
			return nil
		}
		return policy(ctx, actor, operation)
	}
}

// visitsPages is a visitor who has not signed in, or a person in a
// browser: no token, no agent, and not the app's zero Actor.
func visitsPages(actor rastrillo.Actor) bool {
	person := actor.Subject != "" && actor.Credential == "" &&
		actor.Agent == ""
	return actor.Anonymous || person
}
