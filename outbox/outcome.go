package outbox

import (
	"errors"
	"time"
)

// verdict is what an outcome asks of the drain, beyond a plain retry.
type verdict int

const (
	permanent verdict = iota + 1
	uncertain
	retryAfter
	pause
	skip
)

// outcome is the error every wrapper returns. One type, so the drain
// finds the outermost wrapper with a single errors.As.
type outcome struct {
	verdict verdict
	wait    time.Duration
	err     error
	reason  string
}

func (out *outcome) Error() string {
	switch {
	case out.verdict == skip:
		return out.reason
	case out.err != nil:
		return out.err.Error()
	case out.verdict == permanent:
		return "permanent failure"
	case out.verdict == uncertain:
		return "outcome unknown"
	}
	return "try again later"
}

func (out *outcome) Unwrap() error { return out.err }

// Permanent marks err as one no retry can fix, such as a refused
// address: the item is failed now.
func Permanent(err error) error {
	return &outcome{verdict: permanent, err: err}
}

// Uncertain marks err as one after which the item may have been
// delivered, such as a connection lost after the message was written.
// The kind's Uncertain policy decides: Hold parks it as held, Resend
// retries it.
func Uncertain(err error) error {
	return &outcome{verdict: uncertain, err: err}
}

// RetryAfter is a temporary failure that should be retried after wait
// rather than the kind's next backoff step, as a server's Retry-After
// asks. It never fails the item, however many attempts it has used.
func RetryAfter(wait time.Duration, err error) error {
	return &outcome{verdict: retryAfter, wait: wait, err: err}
}

// Pause is a temporary failure that also stops every item of the kind
// for wait, for a rate limit or a daily cap. The item is queued at its
// next backoff step and never failed. The pause lives in this process's
// memory only.
func Pause(wait time.Duration, err error) error {
	return &outcome{verdict: pause, wait: wait, err: err}
}

// Skip ends the item as cancelled, with reason recorded, for a Send that
// finds the delivery is no longer wanted.
func Skip(reason string) error {
	return &outcome{verdict: skip, reason: reason}
}

// settlement is how a send ends: the row's next state and fields.
type settlement struct {
	state    string
	due      int64 // set when queued again
	finished int64 // set when the state is terminal
	note     string
	pause    time.Duration
}

// settle maps what Send returned on the given attempt to the row's next
// state.
func (kind *handler) settle(
	err error, attempts int, now time.Time,
) settlement {
	if err == nil {
		return settlement{state: "sent", finished: now.Unix()}
	}
	var out *outcome
	if !errors.As(err, &out) {
		return kind.retry(attempts, now, err)
	}
	switch out.verdict {
	case permanent:
		return settlement{state: "failed", finished: now.Unix(),
			note: err.Error()}
	case skip:
		return settlement{state: "cancelled", finished: now.Unix(),
			note: out.reason}
	case uncertain:
		if kind.uncertain == Hold {
			return settlement{state: "held", finished: now.Unix(),
				note: err.Error()}
		}
	// A rate limit says nothing about the item, so neither of these ends
	// it. The attempt counts all the same.
	case retryAfter:
		return requeue(now.Add(out.wait), err)
	case pause:
		settled := requeue(now.Add(kind.step(attempts)), err)
		settled.pause = out.wait
		return settled
	}
	return kind.retry(attempts, now, err)
}

// retry queues the row again at its next backoff step, unless that was
// its last attempt.
func (kind *handler) retry(
	attempts int, now time.Time, err error,
) settlement {
	if kind.maxAttempts != Forever && attempts >= kind.maxAttempts {
		return settlement{state: "failed", finished: now.Unix(),
			note: err.Error()}
	}
	return requeue(now.Add(kind.step(attempts)), err)
}

func requeue(due time.Time, err error) settlement {
	return settlement{state: "queued", due: due.Unix(), note: err.Error()}
}

// step is the wait after the given failed attempt; past the last wait
// it repeats the last.
func (kind *handler) step(attempts int) time.Duration {
	return kind.backoff[min(max(attempts, 1), len(kind.backoff))-1]
}
