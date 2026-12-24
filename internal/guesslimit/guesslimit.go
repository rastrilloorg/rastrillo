// Package guesslimit counts guesses at a secret in memory, each one before
// it is checked. A limiter that counts afterwards lets every guess of a
// burst through, because none has been counted when the last one asks.
// password and totp's enrolment use it; internal/sqllimit is the same rule
// kept in a table, for budgets that must outlive the process.
package guesslimit

import (
	"slices"
	"sync"
	"time"
)

// keyCap bounds the memory: past this many keys, each reservation also
// drops the keys whose guesses have all aged out, so a run of made-up
// addresses cannot grow the map faster than the window drains it.
const keyCap = 4096

// Limiter allows limit guesses for each key within window. Its state ends
// with the process.
type Limiter struct {
	limit  int
	window time.Duration

	mutex   sync.Mutex
	guesses map[string][]guess
	newest  uint64
}

type guess struct {
	at time.Time
	id uint64
}

// Held is one counted guess, for giving it back.
type Held struct {
	key string
	id  uint64
}

// New is a Limiter with nothing counted.
func New(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window,
		guesses: map[string][]guess{}}
}

// Reserve counts a guess for key, or reports false when key has none left.
func (limiter *Limiter) Reserve(key string, now time.Time) (Held, bool) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	if len(limiter.guesses) > keyCap {
		for each := range limiter.guesses {
			limiter.prune(each, now)
		}
	}
	counted := limiter.prune(key, now)
	if len(counted) >= limiter.limit {
		return Held{}, false
	}
	limiter.newest++
	limiter.guesses[key] = append(counted,
		guess{at: now, id: limiter.newest})
	return Held{key: key, id: limiter.newest}, true
}

// Release gives a guess back: it was never checked, or it was no miss.
func (limiter *Limiter) Release(held Held) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	limiter.keep(held.key, func(each guess) bool { return each.id != held.id })
}

// Clear forgets key, for the person who has just proved that it is theirs:
// their earlier typos must not linger toward a pause.
func (limiter *Limiter) Clear(key string) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	delete(limiter.guesses, key)
}

func (limiter *Limiter) prune(key string, now time.Time) []guess {
	return limiter.keep(key, func(each guess) bool {
		return now.Sub(each.at) < limiter.window
	})
}

// keep drops the guesses of key that wanted refuses, and key with the last
// of them. Its callers hold the mutex.
func (limiter *Limiter) keep(key string, wanted func(guess) bool) []guess {
	kept := slices.DeleteFunc(limiter.guesses[key],
		func(each guess) bool { return !wanted(each) })
	if len(kept) == 0 {
		delete(limiter.guesses, key)
		return nil
	}
	limiter.guesses[key] = kept
	return kept
}
