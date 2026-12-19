package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/op"
)

// revocable is a Verifier and Rechecker for one write token that a test
// revokes, as apitoken.Store.Revoke would, or narrows to read-only
// scopes. It closes admitted when it first lets the token in.
type revocable struct {
	revoked, narrowed atomic.Bool
	admitted          chan struct{}
	once              sync.Once
}

func newRevocable() *revocable {
	return &revocable{admitted: make(chan struct{})}
}

func (token *revocable) Verify(
	_ context.Context, request *http.Request,
) (rastrillo.Actor, error) {
	if token.revoked.Load() ||
		request.Header.Get("Authorization") != "Bearer agent-write" {
		return rastrillo.Actor{}, fmt.Errorf("revoked: %w", ErrUnauthorized)
	}
	token.once.Do(func() { close(token.admitted) })
	actor := agentWrite
	scope := "write"
	if token.narrowed.Load() {
		scope = "read"
	}
	actor.Grant = &rastrillo.Grant{ID: "g1", Scopes: []string{scope}}
	return actor, nil
}

func (token *revocable) Recheck(
	ctx context.Context, request *http.Request, _ rastrillo.Actor,
) (rastrillo.Actor, error) {
	return token.Verify(ctx, request)
}

// plainToken is the same token behind a Verifier that cannot recheck.
type plainToken struct{ token *revocable }

func (plain plainToken) Verify(
	ctx context.Context, request *http.Request,
) (rastrillo.Actor, error) {
	return plain.token.Verify(ctx, request)
}

// postAsAgent sends body to url over a real connection, so the body
// can stall.
func postAsAgent(t *testing.T, url string, body io.Reader) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer agent-write")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, err.Error()
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	return response.StatusCode, strings.TrimSpace(string(text))
}

func refuseAgents(
	_ context.Context, actor rastrillo.Actor, _ rastrillo.Operation,
) error {
	if actor.Agent != "" {
		return op.Forbidden{Reason: "people only"}
	}
	return nil
}

// A hand-written Route need not call op.Check itself: the policy runs
// before Handle, whether or not the verifier can recheck.
func TestHandRouteRunsThePolicyFirst(t *testing.T) {
	for _, rechecks := range []bool{true, false} {
		var writes atomic.Int32
		write := func(
			_ context.Context, _ *rastrillo.Ctx, response http.ResponseWriter,
			_ *http.Request,
		) {
			writes.Add(1)
			Write(response, http.StatusCreated, map[string]string{})
		}
		settings := config()
		settings.Authorize = refuseAgents
		if rechecks {
			settings.Verify = newRevocable()
		}
		server := httptest.NewServer(
			mustNew(t, settings, createThing(write)))
		status, body := postAsAgent(t, server.URL+"/api/v1/things",
			strings.NewReader(`{}`))
		server.Close()
		if count := writes.Load(); count != 0 || status != 403 {
			t.Errorf("rechecks=%v: the policy refuses agents, yet the "+
				"handler ran %d time(s) and the caller got %d %s",
				rechecks, count, status, body)
		}
	}
}

// storing is a hand-written create that reads one JSON value and never
// looks for the end of the body, then checks the policy and writes.
func storing(stored *[]string, mutex *sync.Mutex) func(
	context.Context, *rastrillo.Ctx, http.ResponseWriter, *http.Request) {
	return func(
		ctx context.Context, rc *rastrillo.Ctx, response http.ResponseWriter,
		request *http.Request,
	) {
		var in struct {
			Title string `json:"title"`
		}
		if json.NewDecoder(request.Body).Decode(&in) != nil {
			Write(response, http.StatusUnprocessableEntity, in)
			return
		}
		operation := desc("things.create", rastrillo.Write).Operation
		if err := op.Check(ctx, rc, operation); err != nil {
			Refuse(response, request, err)
			return
		}
		mutex.Lock()
		*stored = append(*stored, in.Title)
		mutex.Unlock()
		Write(response, http.StatusCreated, in)
	}
}

// A client can stall its body for as long as it likes, so a request
// admitted before its token was revoked must not write after, however
// the handler reads and whether or not the verifier can recheck.
func TestRevokedTokenCannotFinishAStalledWrite(t *testing.T) {
	for _, rechecks := range []bool{true, false} {
		token := newRevocable()
		var mutex sync.Mutex
		var stored []string
		settings := config()
		settings.Verify = plainToken{token}
		if rechecks {
			settings.Verify = token
		}
		server := httptest.NewServer(mustNew(t, settings,
			createThing(storing(&stored, &mutex))))
		reader, writer := io.Pipe()
		done := make(chan int, 1)
		go func() {
			status, _ := postAsAgent(t, server.URL+"/api/v1/things", reader)
			done <- status
		}()
		_, _ = writer.Write([]byte(`{"title":`))
		<-token.admitted
		token.revoked.Store(true)
		_, _ = writer.Write([]byte(`"written after revocation"}`))
		_ = writer.Close()
		status := <-done
		server.Close()
		mutex.Lock()
		if len(stored) != 0 || status != http.StatusUnauthorized {
			t.Errorf("rechecks=%v: revoked mid-body, the request stored "+
				"%q and got %d; want nothing stored and 401",
				rechecks, stored, status)
		}
		mutex.Unlock()
	}
}

// What the token may do is read once the body is in, and the handler
// and its policy see that, not what it could do at the headers.
func TestNarrowedGrantWritesNothing(t *testing.T) {
	token := newRevocable()
	var mutex sync.Mutex
	var stored []string
	settings := config()
	settings.Verify = token
	settings.Authorize = func(
		_ context.Context, actor rastrillo.Actor, operation rastrillo.Operation,
	) error {
		if operation.Access == rastrillo.Write &&
			!slices.Contains(actor.Grant.Scopes, "write") {
			return op.Forbidden{Reason: "the grant is read-only"}
		}
		return nil
	}
	server := httptest.NewServer(mustNew(t, settings,
		createThing(storing(&stored, &mutex))))
	defer server.Close()
	reader, writer := io.Pipe()
	done := make(chan int, 1)
	go func() {
		status, _ := postAsAgent(t, server.URL+"/api/v1/things", reader)
		done <- status
	}()
	_, _ = writer.Write([]byte(`{"title":`))
	<-token.admitted
	token.narrowed.Store(true)
	_, _ = writer.Write([]byte(`"after narrowing"}`))
	_ = writer.Close()
	status := <-done
	mutex.Lock()
	defer mutex.Unlock()
	if len(stored) != 0 || status != http.StatusForbidden {
		t.Fatalf("narrowed mid-body, the request stored %q and got %d; "+
			"want nothing stored and 403", stored, status)
	}
}

// failingLookup cannot recheck, for a reason only the operator should
// read.
type failingLookup struct{ revocable }

func (*failingLookup) Recheck(
	context.Context, *http.Request, rastrillo.Actor,
) (rastrillo.Actor, error) {
	return rastrillo.Actor{}, fmt.Errorf("lookup: db at 10.0.0.5 "+
		"refused: %w", ErrUnavailable)
}

// MCP's SDK writes a body read's error into its answer, so a failed
// check after the body must be the gate's own answer, before any
// handler reads.
func TestFailedBodyCheckIsTheGatesAnswer(t *testing.T) {
	lookup := &failingLookup{revocable: *newRevocable()}
	var handled atomic.Bool
	gate := Gate{Verify: lookup, Logger: config().Logger}
	wrapped := gate.Wrap(http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		handled.Store(true)
		_, err := io.ReadAll(request.Body)
		http.Error(response, fmt.Sprint(err), http.StatusBadRequest)
	}))
	server := httptest.NewServer(wrapped)
	defer server.Close()
	status, body := postAsAgent(t, server.URL, strings.NewReader(`{}`))
	if status != http.StatusServiceUnavailable || handled.Load() ||
		strings.Contains(body, "10.0.0.5") {
		t.Fatalf("got %d %s, handler ran %v; want the gate's 503, no "+
			"handler and no detail", status, body, handled.Load())
	}
}

// An HTTP/2 stream can say its length is 0 and stay open, so only a
// body the server knows is empty skips the check after it.
func TestOpenEmptyBodyIsCheckedWhenItEnds(t *testing.T) {
	token := newRevocable()
	var deletes atomic.Int32
	remove := Route{
		Method: http.MethodDelete, Pattern: "/api/v1/things/{id}",
		Op: desc("things.delete", rastrillo.Write),
		Handle: func(
			_ context.Context, _ *rastrillo.Ctx,
			response http.ResponseWriter, request *http.Request,
		) {
			if !NoBody(response, request) {
				return
			}
			deletes.Add(1)
			response.WriteHeader(http.StatusNoContent)
		},
	}
	settings := config()
	settings.Verify = token
	tree := mustNew(t, settings, remove)
	reader, writer := io.Pipe()
	request := httptest.NewRequest(http.MethodDelete, "/api/v1/things/1",
		reader)
	request.ContentLength = 0
	request.Header.Set("Authorization", "Bearer agent-write")
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		tree.ServeHTTP(recorder, request)
		close(done)
	}()
	<-token.admitted
	token.revoked.Store(true)
	_ = writer.Close()
	<-done
	if deletes.Load() != 0 || recorder.Code != http.StatusUnauthorized {
		t.Fatalf("revoked while the stream stayed open, the delete ran "+
			"%d time(s) and got %d; want none and 401",
			deletes.Load(), recorder.Code)
	}
}

// brokenAfter gives a whole JSON value, then fails instead of ending.
type brokenAfter struct{ value *strings.Reader }

func (body brokenAfter) Read(buffer []byte) (int, error) {
	if body.value.Len() > 0 {
		return body.value.Read(buffer)
	}
	return 0, io.ErrUnexpectedEOF
}

// A handler that decodes one value would take the part that arrived,
// so a body that breaks off is never handed on.
func TestBrokenBodyIsNeverDispatched(t *testing.T) {
	var mutex sync.Mutex
	var stored []string
	settings := config()
	settings.Verify = newRevocable()
	tree := mustNew(t, settings, createThing(storing(&stored, &mutex)))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/things",
		brokenAfter{strings.NewReader(`{"title":"half"}`)})
	request.Header.Set("Authorization", "Bearer agent-write")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	tree.ServeHTTP(recorder, request)
	if len(stored) != 0 || recorder.Code < 400 {
		t.Fatalf("a body that broke off stored %q and got %d; want "+
			"nothing stored and a refusal", stored, recorder.Code)
	}
}

// The cap holds on what the gate buffers, whatever a Before middleware
// did to the body, such as inflating it.
func TestGateCapsTheBodyBeforeMiddlewareHandsIt(t *testing.T) {
	var called atomic.Bool
	settings := config()
	settings.Verify = newRevocable()
	settings.Before = []func(http.Handler) http.Handler{
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(
				response http.ResponseWriter, request *http.Request,
			) {
				inflated := strings.Repeat("x", 2<<20)
				request.Body = io.NopCloser(strings.NewReader(inflated))
				next.ServeHTTP(response, request)
			})
		},
	}
	tree := mustNew(t, settings, createThing(func(
		_ context.Context, _ *rastrillo.Ctx, response http.ResponseWriter,
		_ *http.Request,
	) {
		called.Store(true)
		Write(response, http.StatusCreated, struct{}{})
	}))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/things",
		strings.NewReader(`{}`))
	request.Header.Set("Authorization", "Bearer agent-write")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	tree.ServeHTTP(recorder, request)
	if called.Load() || recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a body inflated past the cap got %d, handler ran %v; "+
			"want 413 and no handler", recorder.Code, called.Load())
	}
}

// The largest cap there is still means the body is read, not dropped.
func TestBodyIsReadUnderTheLargestCap(t *testing.T) {
	var mutex sync.Mutex
	var stored []string
	settings := config()
	settings.Verify = newRevocable()
	settings.MaxBody = math.MaxInt64
	tree := mustNew(t, settings, createThing(storing(&stored, &mutex)))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/things",
		strings.NewReader(`{"title":"kept"}`))
	request.Header.Set("Authorization", "Bearer agent-write")
	request.Header.Set("Content-Type", "application/json")
	tree.ServeHTTP(httptest.NewRecorder(), request)
	if !slices.Equal(stored, []string{"kept"}) {
		t.Fatalf("with MaxBody at its largest, stored %q; want [kept]",
			stored)
	}
}

// signedBody is a Verifier that reads the body to check a signature
// over it, then puts it back for whoever reads next.
type signedBody struct{ token *revocable }

func (signed signedBody) Verify(
	ctx context.Context, request *http.Request,
) (rastrillo.Actor, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil || request.Header.Get("Body-Signature") != string(body) {
		return rastrillo.Actor{}, fmt.Errorf("bad signature: %w",
			ErrUnauthorized)
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	return signed.token.Verify(ctx, request)
}

// The check after the body sees the body, as Verify did.
func TestBodyCheckSeesTheBody(t *testing.T) {
	var mutex sync.Mutex
	var stored []string
	settings := config()
	settings.Verify = signedBody{newRevocable()}
	tree := mustNew(t, settings, createThing(storing(&stored, &mutex)))
	const body = `{"title":"signed"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/things",
		strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer agent-write")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Body-Signature", body)
	recorder := httptest.NewRecorder()
	tree.ServeHTTP(recorder, request)
	if !slices.Equal(stored, []string{"signed"}) {
		t.Fatalf("a correctly signed body got %d and stored %q; want "+
			"[signed]", recorder.Code, stored)
	}
}
