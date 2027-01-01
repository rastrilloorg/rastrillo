package outbox

import (
	"context"
	"fmt"
	"regexp"
	"time"
)

// Policy says what to do with a send whose outcome is unknown, such as
// a connection lost after the message was written.
type Policy int

const (
	// Hold parks the row as held for a person to decide: a duplicate
	// may be worse than a miss.
	Hold Policy = iota + 1
	// Resend tries again as for any other failure, for sends that are
	// safe to repeat.
	Resend
)

// Forever as MaxAttempts retries until the send succeeds.
const Forever = -1

// Waits lists the pauses between attempts: Waits(a, b) retries after a,
// then after b.
func Waits(pauses ...time.Duration) []time.Duration { return pauses }

// Item is one delivery handed to a Kind's Send.
type Item[T any] struct {
	// ID is the row's id.
	ID int64
	// Key is the key it was enqueued under.
	Key string
	// Owner is the subject it belongs to, or empty.
	Owner string
	// Attempt counts the times it was claimed to be sent, from 1. A claim
	// that was cut short counts too, though it may have sent nothing,
	// unless the drain could still give it back.
	Attempt int
	// Payload is what was enqueued.
	Payload T
}

// Kind describes one sort of delivery.
type Kind[T any] struct {
	// Name identifies the kind in the table: lower case letters,
	// digits, '_' and '-', starting with a letter, 64 bytes at most.
	Name string
	// Send delivers one item. A nil return marks it sent.
	Send func(context.Context, Item[T]) error
	// Uncertain is the policy for outcomes that may have delivered;
	// zero is Hold.
	Uncertain Policy
	// Backoff is the wait before each retry; empty is 1m, 5m, 30m, 2h
	// and 8h.
	Backoff []time.Duration
	// MaxAttempts is the attempt whose failure is the last, or Forever;
	// zero is one more than the number of waits. RetryAfter and Pause are
	// not failures, and an item can go on past it with them.
	MaxAttempts int
	// Timeout bounds one Send; zero is a minute.
	Timeout time.Duration
}

// Queue enqueues payloads of one registered kind.
type Queue[T any] struct {
	box  *Box
	kind Kind[T]
}

var kindName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// Register adds kind to box and fills its defaults. It panics on a bad
// or duplicate Name or a nil Send, as op.Define does: those are
// mistakes in the program, not in its input.
func Register[T any](box *Box, kind Kind[T]) *Queue[T] {
	switch {
	case !kindName.MatchString(kind.Name):
		panic(fmt.Sprintf("outbox: kind name %q must match %s",
			kind.Name, kindName))
	case kind.Send == nil:
		panic(fmt.Sprintf("outbox: kind %q has no Send", kind.Name))
	}
	if kind.Uncertain == 0 {
		kind.Uncertain = Hold
	}
	if len(kind.Backoff) == 0 {
		kind.Backoff = Waits(time.Minute, 5*time.Minute,
			30*time.Minute, 2*time.Hour, 8*time.Hour)
	}
	if kind.MaxAttempts == 0 {
		kind.MaxAttempts = len(kind.Backoff) + 1
	}
	if kind.Timeout == 0 {
		kind.Timeout = time.Minute
	}
	box.mu.Lock()
	defer box.mu.Unlock()
	if _, dup := box.kinds[kind.Name]; dup {
		panic(fmt.Sprintf("outbox: kind %q registered twice", kind.Name))
	}
	queue := &Queue[T]{box: box, kind: kind}
	box.kinds[kind.Name] = &handler{
		name:        kind.Name,
		uncertain:   kind.Uncertain,
		backoff:     kind.Backoff,
		maxAttempts: kind.MaxAttempts,
		timeout:     kind.Timeout,
		deliver:     queue.deliver,
	}
	return queue
}
