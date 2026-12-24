package password

import (
	"time"

	"amadan.net/rastrillo/rastrillo/internal/guesslimit"
)

// tooManyAttempts is the message a rate-limited sign-in or sign-up
// renders. It is deliberately distinct from wrongCredentials: the
// limit trips on attempt volume alone, before the email is ever looked
// up, so the message reveals nothing about whether the account exists.
const tooManyAttempts = "Too many attempts. Try again in a few minutes."

// The limiter's policy, fixed rather than configurable until a real
// deployment needs otherwise: maxFailures failed attempts against one
// email inside failureWindow block further attempts until the oldest
// failure ages out. 15 minutes matches the window auth's keymail flow
// gets from signin.NewMemoryLimiter.
//
// Handlers keeps two independent limiters of this type, and which one
// a failure lands in is a security decision, not bookkeeping:
//
//   - The shared budget is spent by wrong credentials at sign-in and
//     by the duplicate-email answer at sign-up, and it gates both
//     doors. Those two failures leak the same fact — whether an
//     address is registered — so letting an attacker switch endpoints
//     for a fresh allowance would defeat the limit.
//
//   - The refusal budget is spent only by a Config.Create policy
//     refusal, and gates sign-up alone. A refusal must cost something,
//     because Hash runs before Create and an unmetered refusal path is
//     a way to burn CPU. It must not cost the shared budget: a
//     refused address is by definition one the attacker does not have
//     an account for, so charging sign-in for it would let a stranger
//     who merely knows an invitee's address post ten refused signups
//     and hold that address at 429 on both doors, renewing it at about
//     one request every 90 seconds. Nothing an unregistered address's
//     visitor does should be able to lock its future owner out.
//
// Keying by email (not client IP) is the deliberate trade-off: it is
// what stops a credential-guessing run against one account, it works
// behind any proxy topology, and the cost — someone hammering a
// victim's email can lock the victim out of sign-in too — is bounded
// to the window, never a permanent lockout. IP-level throttling of
// signup spam and distributed guessing stays a deployment concern (the
// platform's reverse proxy), as SKILL.md says.
//
// An attempt is counted before its password is checked, so that attempts
// sent at once cannot all pass while none has failed yet, and is given
// back unless it failed.
const (
	maxFailures   = 10
	failureWindow = 15 * time.Minute
)

func newLimiter() *guesslimit.Limiter {
	return guesslimit.New(maxFailures, failureWindow)
}

// signupHold is one sign-up attempt, counted against both budgets.
type signupHold struct {
	handlers         *Handlers
	shared, refusals guesslimit.Held
}

// holdSignup counts a sign-up before its password is hashed. Which budget
// it spends is known only once Create has answered, so both must have room.
func (handlers *Handlers) holdSignup(email string) (signupHold, bool) {
	now := time.Now()
	shared, ok := handlers.limit.Reserve(email, now)
	if !ok {
		return signupHold{}, false
	}
	refusals, ok := handlers.refusals.Reserve(email, now)
	if !ok {
		handlers.limit.Release(shared)
		return signupHold{}, false
	}
	return signupHold{handlers, shared, refusals}, true
}

// release gives the attempt back whole: nothing was learned from it.
func (hold signupHold) release() {
	hold.keepRefusal()
	hold.keepShared()
}

// keepShared leaves the attempt counted where Signin sees it.
func (hold signupHold) keepShared() {
	hold.handlers.refusals.Release(hold.refusals)
}

// keepRefusal leaves the attempt counted for sign-up alone.
func (hold signupHold) keepRefusal() {
	hold.handlers.limit.Release(hold.shared)
}
