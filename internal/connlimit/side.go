package connlimit

import (
	"sync"
	"time"
)

// side is the deadline of one direction of a connection. net/http and
// handlers set theirs through asks, and it is in force whenever no call
// of ours is under way. During one, the earlier of the two is.
type side struct {
	mu    sync.Mutex
	set   func(time.Time) error
	asked time.Time
	// ours is fixed when a call begins, so that a handler that sets its
	// own meanwhile does not give a silent client more time.
	ours time.Time
}

func (side *side) asks(deadline time.Time) error {
	side.mu.Lock()
	defer side.mu.Unlock()
	side.asked = deadline
	return side.apply()
}

// begins starts a call that may take limit from now.
func (side *side) begins(limit time.Duration) {
	side.limits(time.Now().Add(limit))
}

func (side *side) ends() { side.limits(time.Time{}) }

func (side *side) limits(ours time.Time) {
	side.mu.Lock()
	defer side.mu.Unlock()
	side.ours = ours
	// An error means the connection is closed. The call itself says so.
	_ = side.apply()
}

func (side *side) apply() error {
	if side.ours.IsZero() ||
		!side.asked.IsZero() && side.asked.Before(side.ours) {
		return side.set(side.asked)
	}
	return side.set(side.ours)
}

// passed reports whether the deadline that was asked for is over, so
// that a call ended because of it and not because of ours.
func (side *side) passed() bool {
	side.mu.Lock()
	defer side.mu.Unlock()
	return !side.asked.IsZero() && !time.Now().Before(side.asked)
}
