package connlimit

import (
	"errors"
	"io"
	"math"
	"net"
	"syscall"
)

// fileSender is a connection that can have the system send a file
// itself, as *net.TCPConn does with sendfile.
type fileSender interface {
	net.Conn
	io.ReaderFrom
}

// fileConn is a Conn over a fileSender. It is a type of its own because
// net/http copies through its own buffer for a connection without
// ReadFrom, such as a unix socket.
type fileConn struct {
	*Conn
	raw fileSender
}

// ReadFrom sends a file without copying it through the app. Anything
// else is copied piece by piece, also another connection: once splice
// stops half-way, what it had already read is lost.
func (conn *fileConn) ReadFrom(source io.Reader) (int64, error) {
	if conn.hijacked.Load() {
		return conn.raw.ReadFrom(source)
	}
	part, ok := source.(*io.LimitedReader)
	if !ok {
		part = &io.LimitedReader{R: source, N: math.MaxInt64}
	}
	file, isFile := part.R.(syscall.Conn)
	if _, isConn := part.R.(net.Conn); !isFile || isConn {
		return io.Copy(writerOnly{conn}, source)
	}
	sent, err := conn.sendFile(file, part)
	if errors.Is(err, errNotSent) {
		var copied int64
		copied, err = io.Copy(writerOnly{conn}, source)
		sent += copied
	}
	return sent, err
}

func (conn *fileConn) sendFile(
	file syscall.Conn, part *io.LimitedReader,
) (int64, error) {
	left := &io.LimitedReader{R: unread{file}, N: part.N}
	total := int64(0)
	err := conn.whileMoving(func() (int64, error) {
		sent, err := conn.raw.ReadFrom(left)
		total += sent
		return sent, err
	})
	part.N -= total
	return total, err
}

// errNotSent says that the system cannot send this file itself.
var errNotSent = errors.New("connlimit: not sent by the system")

// unread is a file that only the system may read. net would otherwise
// copy it through a buffer, and lose what is in there at a deadline.
type unread struct{ syscall.Conn }

func (unread) Read([]byte) (int, error) { return 0, errNotSent }

type writerOnly struct{ io.Writer }
