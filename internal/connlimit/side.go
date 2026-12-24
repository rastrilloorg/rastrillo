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
	limit time.Duration
}

func (side *side) asks(deadline time.Time) error {
	side.mu.Lock()
	defer side.mu.Unlock()
	side.asked = deadline
	return side.apply()
}

// limits starts a call that may take limit from now, and with 0 ends it.
func (side *side) limits(limit time.Duration) {
	side.mu.Lock()
	defer side.mu.Unlock()
	side.limit = limit
	// An error means the connection is closed. The call itself says so.
	_ = side.apply()
}

func (side *side) apply() error {
	if side.limit == 0 {
		return side.set(side.asked)
	}
	ours := time.Now().Add(side.limit)
	if !side.asked.IsZero() && side.asked.Before(ours) {
		return side.set(side.asked)
	}
	return side.set(ours)
}

// passed reports whether the deadline that was asked for is over, so
// that a call ended because of it and not because of ours.
func (side *side) passed() bool {
	side.mu.Lock()
	defer side.mu.Unlock()
	return !side.asked.IsZero() && !time.Now().Before(side.asked)
}
