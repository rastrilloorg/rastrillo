package connlimit

import (
	"testing"
	"time"
)

// until waits for the server to reach a state that no client can see.
func (room *room) until(t *testing.T, what string, reached func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); ; {
		room.mu.Lock()
		done := reached()
		room.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not so within %v", what, patience)
		}
		time.Sleep(time.Millisecond)
	}
}

// untilWaiting waits until this many handlers wait for more of a body.
func (room *room) untilWaiting(t *testing.T, bodies int) {
	t.Helper()
	room.until(t, "handlers waiting for a body", func() bool {
		return room.waiting(true) == bodies
	})
}

func (room *room) waiting(counted bool) int {
	count := 0
	for place := room.arriving.Front(); place != nil; place = place.Next() {
		conn := place.Value.(*Conn)
		if conn.mayEnd && conn.counted == counted {
			count++
		}
	}
	return count
}

func (room *room) untilIdle(t *testing.T, connections int) {
	t.Helper()
	room.until(t, "idle connections", func() bool {
		return room.idle.Len() == connections
	})
}

// arrived waits for a handler's signal.
func arrived[T any](t *testing.T, signals <-chan T, what string) T {
	t.Helper()
	select {
	case signal := <-signals:
		return signal
	case <-time.After(patience):
		t.Fatalf("%s: not within %v", what, patience)
		panic("unreachable")
	}
}
