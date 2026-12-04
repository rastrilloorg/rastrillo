package op

import (
	"context"
	"errors"
	"testing"

	rastrillo "amadan.net/rastrillo/rastrillo"
)

// policy is the shape of Ctx.Authorize, named so a table can hold one.
type policy = func(
	context.Context, rastrillo.Actor, rastrillo.Operation,
) error

// A page request from someone who has not signed in reaches Check with
// an anonymous actor. A resource with no owner scope has nothing to keep
// that caller to their own rows, so the default refuses them everything
// there, reads included, whether the app named DefaultPolicy or left
// Authorize nil. Before, both let that caller write such a resource.
func TestTheDefaultRefusesAnAnonymousCallerAnUnscopedResource(
	t *testing.T,
) {
	anonymous := rastrillo.Actor{Anonymous: true}
	for _, authorize := range []struct {
		name   string
		policy policy
	}{{"nil Authorize", nil}, {"DefaultPolicy", DefaultPolicy}} {
		for _, access := range []rastrillo.Access{
			rastrillo.Read, rastrillo.Write,
		} {
			operation := rastrillo.Operation{ID: "ticket_types.x",
				Resource: "ticket_types", Access: access}
			rc := &rastrillo.Ctx{Actor: anonymous,
				Authorize: authorize.policy}
			err := Check(context.Background(), rc, operation)
			var forbidden Forbidden
			if !errors.As(err, &forbidden) {
				t.Errorf("%s: an anonymous %s: got %v, want Forbidden",
					authorize.name, access, err)
			}
		}
	}
}

// The app itself, a job or a sidecar, has the zero Actor and is not
// anonymous: it keeps every unscoped operation.
func TestTheDefaultStillLetsTheAppUseAnUnscopedResource(t *testing.T) {
	for _, access := range []rastrillo.Access{
		rastrillo.Read, rastrillo.Write,
	} {
		operation := rastrillo.Operation{ID: "ticket_types.x",
			Resource: "ticket_types", Access: access}
		err := Check(context.Background(), &rastrillo.Ctx{}, operation)
		if err != nil {
			t.Errorf("the app's own %s: got %v, want nil", access, err)
		}
	}
}

// PublicReads is the one switch that shows a resource with no scope to
// visitors: only reads, only of the resources it names, and only on the
// pages. Everything else is the wrapped policy's answer.
func TestPublicReadsOpensOnlyReadsOfTheNamedResources(t *testing.T) {
	refuse := func(
		context.Context, rastrillo.Actor, rastrillo.Operation,
	) error {
		return Forbidden{Reason: "the app's policy"}
	}
	read := rastrillo.Operation{ID: "ticket_types.list",
		Resource: "ticket_types", Access: rastrillo.Read}
	write := rastrillo.Operation{ID: "ticket_types.create",
		Resource: "ticket_types", Access: rastrillo.Write}
	other := rastrillo.Operation{ID: "orders.list", Resource: "orders",
		Access: rastrillo.Read}
	anonymous := rastrillo.Actor{Anonymous: true}
	person := rastrillo.Actor{Subject: "ada", Access: rastrillo.Write}
	token := rastrillo.Actor{Subject: "ada", Credential: "x",
		Access: rastrillo.Read}
	cases := []struct {
		name      string
		policy    policy
		actor     rastrillo.Actor
		operation rastrillo.Operation
		allowed   bool
	}{
		{"an anonymous read", refuse, anonymous, read, true},
		{"a signed-in read", refuse, person, read, true},
		{"an anonymous write", refuse, anonymous, write, false},
		{"a resource it does not name", refuse, anonymous, other, false},
		{"a token's read", refuse, token, read, false},
		{"the app goes to the policy", refuse, rastrillo.Actor{}, read,
			false},
		{"an agent with no token goes to the policy", refuse,
			rastrillo.Actor{Subject: "ada", Agent: "Claude"}, read, false},
		{"a scoped read goes to the policy", refuse, person,
			rastrillo.Operation{ID: "ticket_types.list",
				Resource: "ticket_types", Scoped: true,
				Access: rastrillo.Read}, false},
		{"nil wraps DefaultPolicy", nil, anonymous, write, false},
		{"nil still reads", nil, anonymous, read, true},
	}
	for _, each := range cases {
		authorize := PublicReads(each.policy, "ticket_types")
		err := Check(context.Background(), &rastrillo.Ctx{
			Actor: each.actor, Authorize: authorize}, each.operation)
		if each.allowed && err != nil {
			t.Errorf("%s: got %v, want nil", each.name, err)
		}
		var forbidden Forbidden
		if !each.allowed && !errors.As(err, &forbidden) {
			t.Errorf("%s: got %v, want Forbidden", each.name, err)
		}
	}
}

// An anonymous caller in the audit trail says so: before, it was
// written as the app.
func TestAnAnonymousActorIsWrittenAsAnonymous(t *testing.T) {
	got := rastrillo.Actor{Anonymous: true}.String()
	if got != "anonymous" {
		t.Errorf("String() = %q, want %q", got, "anonymous")
	}
}
