// Package connlimit keeps the connections of an http.Server in bounds:
// how many are open, how many requests are at work, and how long a
// client may stand still. rastrillo.Serve installs it.
//
// It works on the connection, not on the request, because net/http
// itself reads a body that no handler asked for, and writes the last of
// an answer after the handler returned.
package connlimit

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Config is what Install needs. Every field is required.
type Config struct {
	// Most is how many connections may be open, at least 2. Requests at
	// work take at most seven eighths of them.
	Most int
	// Silence is how long a body may send nothing, and how long the
	// client may take nothing of an answer.
	Silence time.Duration
	// AlwaysAnswered picks the requests that are served even when no
	// more may be at work. They must need no real work: their
	// connection may be closed to make room for another.
	AlwaysAnswered func(*http.Request) bool
	// Busy answers a request that finds every place taken.
	Busy http.Handler
}

type connKey struct{}

// Install sets the server's Handler, ConnContext and ConnState, and
// returns the listener to serve on. Call it once, before Serve.
func Install(
	server *http.Server, listener net.Listener, config Config,
) net.Listener {
	room := newRoom(config.Most)
	server.Handler = gate(room, config, server.Handler)
	server.ConnContext = func(
		ctx context.Context, conn net.Conn,
	) context.Context {
		return context.WithValue(ctx, connKey{}, limited(conn))
	}
	server.ConnState = func(conn net.Conn, state http.ConnState) {
		switch state {
		case http.StateActive:
			limited(conn).startsRequest()
		case http.StateIdle:
			limited(conn).endsRequest()
			room.rests(limited(conn))
		case http.StateHijacked:
			room.handsOver(limited(conn))
		}
	}
	return &roomListener{
		Listener: listener, room: room, silence: config.Silence}
}

func limited(conn net.Conn) *Conn {
	return conn.(interface{ limited() *Conn }).limited()
}

// gate lets a request through when there is a place for it.
func gate(room *room, config Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		conn := request.Context().Value(connKey{}).(*Conn)
		defer room.returned(conn)
		hasBody := request.ContentLength != 0
		always := config.AlwaysAnswered(request)
		if room.admits(conn, always, hasBody) {
			next.ServeHTTP(response, request)
			return
		}
		if hasBody {
			// Kept open, net/http would wait for the body first.
			response.Header().Set("Connection", "close")
		}
		config.Busy.ServeHTTP(response, request)
	})
}

type roomListener struct {
	net.Listener
	room    *room
	silence time.Duration
}

func (listener *roomListener) Accept() (net.Conn, error) {
	for {
		raw, err := listener.Listener.Accept()
		if err != nil {
			return nil, err
		}
		conn := newConn(raw, listener.room, listener.silence)
		if !listener.room.enters(conn) {
			raw.Close()
			continue
		}
		if sender, ok := raw.(fileSender); ok {
			return &fileConn{Conn: conn, raw: sender}, nil
		}
		return conn, nil
	}
}

// Close also ends the making of room: a server told to stop finishes
// the requests it has.
func (listener *roomListener) Close() error {
	listener.room.closes()
	return listener.Listener.Close()
}
