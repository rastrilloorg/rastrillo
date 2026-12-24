package connlimit

import (
	"bytes"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"time"
)

// looks is how often within Silence a write that cannot go on tries
// again, so an answer that nobody takes ends at most a tenth late.
const looks = 10

// Conn is one connection of the server. A handler that hijacks it gets a
// Conn that passes everything on, with no deadlines of ours.
type Conn struct {
	net.Conn
	room    *room
	silence time.Duration
	reads   side
	writes  side
	// buffer is what net/http reads this connection into; see forBody.
	buffer []byte
	// stalled is set once the body sent nothing for too long.
	stalled bool
	// serving is set from the end of a request's headers to that of its
	// answer, and begun once the answer has started.
	serving  atomic.Bool
	begun    atomic.Bool
	hijacked atomic.Bool
	standing
}

func newConn(raw net.Conn, room *room, silence time.Duration) *Conn {
	return &Conn{
		Conn: raw, room: room, silence: silence,
		reads:  side{set: raw.SetReadDeadline},
		writes: side{set: raw.SetWriteDeadline},
	}
}

func (conn *Conn) limited() *Conn { return conn }

// startsRequest is called when the headers are in. It does not wait for
// the handler, because net/http answers some requests itself and reads
// their bodies too.
func (conn *Conn) startsRequest() {
	conn.begun.Store(false)
	conn.serving.Store(true)
}

func (conn *Conn) endsRequest() { conn.serving.Store(false) }

func (conn *Conn) SetReadDeadline(deadline time.Time) error {
	return conn.reads.asks(deadline)
}

func (conn *Conn) SetWriteDeadline(deadline time.Time) error {
	return conn.writes.asks(deadline)
}

func (conn *Conn) SetDeadline(deadline time.Time) error {
	return errors.Join(conn.reads.asks(deadline),
		conn.writes.asks(deadline))
}

func (conn *Conn) Close() error {
	conn.room.leaves(conn)
	return conn.Conn.Close()
}

// CloseWrite lets net/http say that an answer is complete before it
// closes a connection with unread bytes, which would cut the answer off.
func (conn *Conn) CloseWrite() error {
	half, ok := conn.Conn.(interface{ CloseWrite() error })
	if !ok {
		return errors.ErrUnsupported
	}
	return half.CloseWrite()
}

// CloseRead is for a handler that hijacks the connection.
func (conn *Conn) CloseRead() error {
	half, ok := conn.Conn.(interface{ CloseRead() error })
	if !ok {
		return errors.ErrUnsupported
	}
	return half.CloseRead()
}

// SyscallConn is for a handler that hijacks the connection and sets
// options on its socket.
func (conn *Conn) SyscallConn() (syscall.RawConn, error) {
	raw, ok := conn.Conn.(syscall.Conn)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return raw.SyscallConn()
}

func (conn *Conn) Read(into []byte) (int, error) {
	switch {
	case conn.hijacked.Load():
		return conn.Conn.Read(into)
	case conn.buffer == nil:
		conn.buffer = into[:cap(into)]
	case !conn.forBody(into):
		return conn.Conn.Read(into)
	}
	if conn.serving.Load() {
		return conn.readBody(into)
	}
	count, err := conn.Conn.Read(into)
	if count > 0 {
		conn.room.arrives(conn)
	}
	return count, err
}

// forBody tells a read for a request from the one net/http leaves
// waiting while a handler works, to notice a client that goes away. A
// deadline on that one would cancel the handler's context.
//
// net/http reads requests through one buffer, made before the first
// read, or straight into memory at least as large. The waiting read has
// a byte of its own. Every part of a buffer ends, by capacity, where the
// whole does.
func (conn *Conn) forBody(into []byte) bool {
	if len(into) >= len(conn.buffer) {
		return true
	}
	whole := into[:cap(into)]
	return &whole[len(whole)-1] == &conn.buffer[len(conn.buffer)-1]
}

func (conn *Conn) readBody(into []byte) (int, error) {
	if conn.stalled {
		// net/http reads on after a failure, to empty the connection
		// before it answers. It must not wait for the silence again.
		return 0, os.ErrDeadlineExceeded
	}
	conn.room.waits(conn)
	defer conn.room.received(conn)
	conn.reads.begins(conn.silence)
	defer conn.reads.ends()
	count, err := conn.Conn.Read(into)
	conn.stalled = errors.Is(err, os.ErrDeadlineExceeded) &&
		!conn.reads.passed()
	return count, err
}

func (conn *Conn) Write(answer []byte) (int, error) {
	if conn.hijacked.Load() {
		return conn.Conn.Write(answer)
	}
	// 100 Continue and its like come before the answer.
	if conn.serving.Load() && !conn.begun.Load() &&
		!bytes.HasPrefix(answer, []byte("HTTP/1.1 1")) {
		conn.begun.Store(true)
		conn.room.answers(conn)
	}
	written := 0
	err := conn.whileMoving(func() (int64, error) {
		count, err := conn.Conn.Write(answer[written:])
		written += count
		return int64(count), err
	})
	return written, err
}

// whileMoving calls send again each time its deadline passes, until the
// client has taken nothing for conn.silence. send goes on from where it
// stopped.
//
// Asking again is what notices a slow client. The system reports room
// for more only once a good part of its buffer is empty, which can take
// far longer than the silence, but it takes more as soon as any is.
func (conn *Conn) whileMoving(send func() (int64, error)) error {
	defer conn.writes.ends()
	moved := time.Now()
	for {
		conn.writes.begins(conn.silence / looks)
		sent, err := send()
		switch {
		case !errors.Is(err, os.ErrDeadlineExceeded),
			conn.writes.passed():
			return err
		case sent > 0:
			moved = time.Now()
		case time.Since(moved) >= conn.silence:
			return err
		}
	}
}
