package connlimit

import (
	"container/list"
	"sync"
)

// room counts the connections of one server and picks the one to close
// when another needs its place.
//
// A connection that no request is counted for is always in a queue, and
// may be closed. Counted requests take at most seven eighths of the
// places, so there is always one to close for a new connection.
type room struct {
	mu   sync.Mutex
	most int
	// mostWorking is how many requests may be counted.
	mostWorking int
	open        int
	working     int
	closing     bool
	// idle holds the connections that wait for a request, and arriving
	// those that a request is coming in on, each longest first.
	idle     *list.List
	arriving *list.List
}

// standing is what room knows about one connection. room.mu guards it.
type standing struct {
	queue *list.List
	place *list.Element
	// mayEnd is false while a handler is at work. Its connection can be
	// in arriving all the same, to keep its place there while the handler
	// deals with one piece of the body and has not asked for the next.
	mayEnd bool
	// counted is set from the start of a request to the end of its
	// answer, or of its connection when a handler took that over.
	counted bool
	// inHandler and answered tell a handler that has begun to answer,
	// and so is at work even while it reads more of the body.
	inHandler bool
	answered  bool
	gone      bool
}

func newRoom(most int) *room {
	return &room{
		most: most, mostWorking: mostWorking(most),
		idle: list.New(), arriving: list.New(),
	}
}

// enters takes in a new connection, closing another if every place is
// taken. False means there is no place for it.
func (room *room) enters(conn *Conn) bool {
	room.mu.Lock()
	var ended *Conn
	if room.open >= room.most && !room.closing {
		ended = room.longestIdle()
		if ended == nil {
			ended = room.longestArriving(false)
		}
		room.leavesLocked(ended)
	}
	entered := !room.closing && room.open < room.most
	if entered {
		room.open++
		room.queues(conn, room.idle)
	}
	room.mu.Unlock()
	if ended != nil {
		ended.Close()
	}
	return entered
}

// admits starts a request. False means that every request allowed at
// once is at work. One that still waits for its body gives up its place,
// so that bodies that never come cannot keep the app busy.
//
// A request that is refused, or always answered, is not counted. Its
// connection may be closed even in the moment between the start of its
// handler and its one small write: protected, a client that takes no
// answers could hold a place.
func (room *room) admits(conn *Conn, always, hasBody bool) bool {
	room.mu.Lock()
	if conn.gone {
		// Closed to make room while its headers were read.
		room.mu.Unlock()
		return false
	}
	conn.inHandler, conn.answered = true, false
	var ended *Conn
	if !always && room.working >= room.mostWorking && !room.closing {
		ended = room.longestArriving(true)
		room.leavesLocked(ended)
	}
	room.queues(conn, room.arriving)
	if !always && room.working < room.mostWorking {
		room.counts(conn, hasBody)
	}
	admitted := always || conn.counted
	room.mu.Unlock()
	if ended != nil {
		ended.Close()
	}
	return admitted
}

// returned is called when the handler is done, while net/http may still
// be writing the answer or reading away the body.
func (room *room) returned(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	conn.inHandler = false
}

// rests is called when the answer is out and the connection waits for
// the next request.
func (room *room) rests(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	room.uncounts(conn)
	room.queues(conn, room.idle)
}

// handsOver is called when a handler hijacks the connection. It stays
// counted until the handler closes it.
func (room *room) handsOver(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	conn.hijacked.Store(true)
	room.unqueues(conn)
}

// arrives is called when bytes of a new request came in.
func (room *room) arrives(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	room.queues(conn, room.arriving)
}

// waits is called when a handler, or net/http after it, starts to wait
// for more of the body.
func (room *room) waits(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	if !conn.answered || !conn.inHandler {
		room.queues(conn, room.arriving)
	}
}

// received is called when that wait is over.
func (room *room) received(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	conn.mayEnd = !conn.counted
}

// answers is called when the first bytes of the answer go out.
func (room *room) answers(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	conn.answered = true
	if conn.inHandler && conn.counted {
		conn.mayEnd = false
	}
}

func (room *room) leaves(conn *Conn) {
	room.mu.Lock()
	defer room.mu.Unlock()
	room.leavesLocked(conn)
}

func (room *room) closes() {
	room.mu.Lock()
	defer room.mu.Unlock()
	room.closing = true
}

// The rest needs room.mu held.

func (room *room) leavesLocked(conn *Conn) {
	if conn == nil || conn.gone {
		return
	}
	conn.gone = true
	room.unqueues(conn)
	// Its handler may still run, but gets an error at its next read and
	// ends. Counted until then, bodies that never come could keep the
	// app busy.
	room.uncounts(conn)
	room.open--
}

// counts puts a request at work. One with a body keeps the place it got
// when it began to arrive, for when its handler waits for more.
func (room *room) counts(conn *Conn, hasBody bool) {
	conn.counted = true
	room.working++
	conn.mayEnd = false
	if !hasBody {
		room.unqueues(conn)
	}
}

func (room *room) uncounts(conn *Conn) {
	if conn.counted {
		conn.counted = false
		room.working--
	}
}

// queues marks conn as one that may be closed. Already in the queue, it
// keeps its place.
func (room *room) queues(conn *Conn, queue *list.List) {
	if conn.gone {
		return
	}
	conn.mayEnd = true
	if conn.queue == queue {
		return
	}
	room.unqueues(conn)
	conn.mayEnd = true
	conn.queue, conn.place = queue, queue.PushBack(conn)
}

func (room *room) unqueues(conn *Conn) {
	conn.mayEnd = false
	if conn.queue != nil {
		conn.queue.Remove(conn.place)
		conn.queue, conn.place = nil, nil
	}
}

func (room *room) longestIdle() *Conn {
	if first := room.idle.Front(); first != nil {
		return first.Value.(*Conn)
	}
	return nil
}

// longestArriving is nil when no connection in arriving may be closed.
// With counted it looks only at those whose request is counted.
func (room *room) longestArriving(counted bool) *Conn {
	for place := room.arriving.Front(); place != nil; place = place.Next() {
		conn := place.Value.(*Conn)
		if conn.mayEnd && (conn.counted || !counted) {
			return conn
		}
	}
	return nil
}
