package tickets

import (
	"context"

	"amadan.net/rastrillo/rastrillo"
)

// OpenToEveryone is this example's policy: every visitor may use every
// screen, the admin ones too. The example has no sign-in, so every
// visitor is anonymous, and op.DefaultPolicy refuses anonymous callers
// every resource with no owner scope. Never ship it: a real app signs
// people in and says in its Authorize who may change what.
func OpenToEveryone(
	context.Context, rastrillo.Actor, rastrillo.Operation,
) error {
	return nil
}
