package carlos

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// nextDueCapture records the one request PushNextDue made, with the body
// raw because the exact bytes are the contract.
type nextDueCapture struct {
	method, path, auth string
	body               string
}

func nextDueRecorder(status int, got *nextDueCapture) http.Handler {
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		got.method, got.path = req.Method, req.URL.Path
		got.auth = req.Header.Get("Authorization")
		got.body = strings.TrimSpace(string(raw))
		resp.WriteHeader(status)
	})
}

func TestPushNextDueSends(t *testing.T) {
	var got nextDueCapture
	controlSocket(t, nextDueRecorder(http.StatusNoContent, &got))
	// A non-UTC zone: the wire value is an instant, not a wall time.
	at := time.Date(2026, 1, 1, 1, 0, 0, 0, time.FixedZone("IST", 3600))
	if err := PushNextDue(context.Background(), at); err != nil {
		t.Fatalf("PushNextDue: %v", err)
	}
	if got.method != http.MethodPut || got.path != "/next-due" {
		t.Errorf("request = %s %s, want PUT /next-due", got.method, got.path)
	}
	if got.auth != "Bearer sekrit" {
		t.Errorf("Authorization = %q, want the instance token", got.auth)
	}
	if want := `{"due":1767225600}`; got.body != want {
		t.Errorf("body = %s, want %s", got.body, want)
	}
}

func TestPushNextDueZero(t *testing.T) {
	var got nextDueCapture
	controlSocket(t, nextDueRecorder(http.StatusNoContent, &got))
	if err := PushNextDue(context.Background(), time.Time{}); err != nil {
		t.Fatalf("PushNextDue: %v", err)
	}
	if want := `{"due":0}`; got.body != want {
		t.Errorf("body = %s, want %s", got.body, want)
	}
}

func TestPushNextDueTooFar(t *testing.T) {
	var got nextDueCapture
	controlSocket(t, nextDueRecorder(http.StatusNoContent, &got))
	err := PushNextDue(context.Background(), time.Now().Add(MaxAhead+time.Hour))
	if err == nil {
		t.Fatal("a time past MaxAhead was accepted")
	}
	if got.method != "" {
		t.Fatalf("a time past MaxAhead reached the socket as %s", got.method)
	}
}

func TestPushNextDueStatuses(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusNotFound, ErrNoNextDuePush},
	} {
		var got nextDueCapture
		controlSocket(t, nextDueRecorder(tc.status, &got))
		err := PushNextDue(context.Background(), time.Now())
		if !errors.Is(err, tc.want) {
			t.Errorf("%d gave %v, want %v", tc.status, err, tc.want)
		}
	}

	var got nextDueCapture
	controlSocket(t, nextDueRecorder(http.StatusInternalServerError, &got))
	err := PushNextDue(context.Background(), time.Now())
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusInternalServerError {
		t.Fatalf("500 gave %v, want *StatusError with Status 500", err)
	}
}

func TestPushNextDueOffCarlos(t *testing.T) {
	t.Setenv(socketEnv, "")
	err := PushNextDue(context.Background(), time.Now())
	if !errors.Is(err, ErrNotOnCarlos) {
		t.Fatalf("no socket gave %v, want ErrNotOnCarlos", err)
	}
}

func TestPushNextDueRefusesRedirect(t *testing.T) {
	var followed bool
	handler := func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/elsewhere" {
			followed = true
			resp.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(resp, req, "/elsewhere", http.StatusFound)
	}
	controlSocket(t, http.HandlerFunc(handler))
	err := PushNextDue(context.Background(), time.Now())
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusFound {
		t.Fatalf("302 gave %v, want *StatusError with Status 302", err)
	}
	if followed {
		t.Error("the redirect target received a request")
	}
}
