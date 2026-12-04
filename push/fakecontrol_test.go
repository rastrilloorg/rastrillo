package push

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// fakeAnswer is one scripted answer. A status of 200 sends body (or the
// default Apple answer when body is empty); anything else sends
// {"code": code} and Retry-After when set.
type fakeAnswer struct {
	status     int
	code       string
	retryAfter string
	body       string
}

// fakeControl is a control socket that speaks POST /v1/push as the
// CARLOS agent does: the bearer, then the next scripted answer.
type fakeControl struct {
	socket string
	token  string

	mutex    sync.Mutex
	answers  []fakeAnswer
	bodies   [][]byte
	headers  []http.Header
	inFlight int
	peak     int
	hold     chan struct{}
}

// newFakeControl serves on a socket in a short temporary directory:
// macOS refuses a socket path over 104 bytes, which t.TempDir passes.
func newFakeControl(t *testing.T, answers ...fakeAnswer) *fakeControl {
	t.Helper()
	dir, err := os.MkdirTemp("", "pushsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	fake := &fakeControl{
		socket:  filepath.Join(dir, "control.sock"),
		token:   "test-admin-token",
		answers: answers,
	}
	listener, err := net.Listen("unix", fake.socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/push", fake.serve)
	server := &http.Server{Handler: mux}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return fake
}

func (fake *fakeControl) serve(
	response http.ResponseWriter, request *http.Request,
) {
	got := []byte(request.Header.Get("Authorization"))
	if subtle.ConstantTimeCompare(got, []byte("Bearer "+fake.token)) != 1 {
		http.Error(response, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(request.Body)
	fake.mutex.Lock()
	fake.inFlight++
	fake.peak = max(fake.peak, fake.inFlight)
	fake.mutex.Unlock()
	defer func() {
		fake.mutex.Lock()
		fake.inFlight--
		fake.mutex.Unlock()
	}()
	if fake.hold != nil {
		<-fake.hold
	}
	answer := fake.next(body, request.Header.Clone())
	if answer.retryAfter != "" {
		response.Header().Set("Retry-After", answer.retryAfter)
	}
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(answer.status)
	switch {
	case answer.body != "":
		_, _ = response.Write([]byte(answer.body))
	case answer.status == http.StatusOK:
		_, _ = response.Write([]byte(`{"status":200,"apns_id":"apple-id"}`))
	default:
		_ = json.NewEncoder(response).Encode(map[string]string{
			"code": answer.code})
	}
}

// next records the request and pops the next answer; the last repeats,
// and with none scripted the answer is Apple's 200.
func (fake *fakeControl) next(body []byte, header http.Header) fakeAnswer {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.bodies = append(fake.bodies, body)
	fake.headers = append(fake.headers, header)
	if len(fake.answers) == 0 {
		return fakeAnswer{status: http.StatusOK}
	}
	answer := fake.answers[0]
	if len(fake.answers) > 1 {
		fake.answers = fake.answers[1:]
	}
	return answer
}

// requests is how many pushes reached the platform.
func (fake *fakeControl) requests() int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return len(fake.bodies)
}

func (fake *fakeControl) sender() Sender {
	return Submit(fake.socket, fake.token)
}
