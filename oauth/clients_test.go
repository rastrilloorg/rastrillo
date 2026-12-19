package oauth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/oauth"
)

func newClients(t *testing.T) (*oauth.Clients, oauth.Store, *time.Time) {
	t.Helper()
	store, now := newStore(t), t0
	clients := oauth.NewClients(store, oauth.NewFetcher(), 0,
		func() time.Time { return now })
	return clients, store, &now
}

func post(
	clients *oauth.Clients,
	addr, body string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/oauth/register",
		strings.NewReader(body))
	request.RemoteAddr = addr + ":4000"
	recorder := httptest.NewRecorder()
	clients.Register(recorder, request)
	return recorder
}

const goodBody = `{"client_name":"Agent",
 "redirect_uris":["https://agent.example/cb","http://127.0.0.1:9/cb"],
 "grant_types":["authorization_code","refresh_token"],
 "response_types":["code"],"token_endpoint_auth_method":"none"}`

func TestRegister(t *testing.T) {
	clients, _, _ := newClients(t)
	recorder := post(clients, "192.0.2.1", goodBody)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	if cc := recorder.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var got struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
		GrantTypes   []string `json:"grant_types"`
		ResponseType []string `json:"response_types"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9A-Za-z]{22}$`).MatchString(got.ClientID) {
		t.Errorf("client_id = %q", got.ClientID)
	}
	if got.ClientName != "Agent" || len(got.RedirectURIs) != 2 ||
		len(got.GrantTypes) != 2 || got.ResponseType[0] != "code" ||
		got.AuthMethod != "none" {
		t.Errorf("metadata = %+v", got)
	}
	cl, err := clients.Resolve(context.Background(), got.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	if cl.Name != "Agent" || cl.Document || len(cl.Redirects) != 2 {
		t.Errorf("resolved = %+v", cl)
	}
	again := post(clients, "192.0.2.1", goodBody)
	if again.Body.String() == recorder.Body.String() {
		t.Error("two registrations got the same client_id")
	}
}

// Every client gets both grant types, so the answer says both whatever
// was asked: a client that named one would get the other all the same.
func TestRegisterAnswersGrantTypesGranted(t *testing.T) {
	for _, asked := range []string{
		``, `,"grant_types":[]`, `,"grant_types":["authorization_code"]`,
		`,"grant_types":["refresh_token"]`,
	} {
		clients, _, _ := newClients(t)
		recorder := post(clients, "192.0.2.1", `{"client_name":"A",
 "redirect_uris":["https://a.example/cb"]`+asked+`}`)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("%s: status %d: %s", asked, recorder.Code, recorder.Body)
		}
		var got struct {
			GrantTypes []string `json:"grant_types"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &got)
		if !slices.Equal(got.GrantTypes,
			[]string{"authorization_code", "refresh_token"}) {
			t.Errorf("asked %q: grant_types = %v", asked, got.GrantTypes)
		}
	}
}

func TestRegisterRefuses(t *testing.T) {
	tests := []struct{ name, body, code string }{
		{"http redirect", `{"client_name":"A",
 "redirect_uris":["http://app.example/cb"]}`, "invalid_redirect_uri"},
		{"custom scheme", `{"client_name":"A",
 "redirect_uris":["app://cb"]}`, "invalid_redirect_uri"},
		{"fragment", `{"client_name":"A",
 "redirect_uris":["https://a.example/cb#x"]}`, "invalid_redirect_uri"},
		{"no redirects", `{"client_name":"A"}`, "invalid_redirect_uri"},
		{"quote in redirect", `{"client_name":"A",
 "redirect_uris":["https://a.example/c\"b"]}`, "invalid_redirect_uri"},
		{"space in redirect", `{"client_name":"A",
 "redirect_uris":["https://a.example/c b"]}`, "invalid_redirect_uri"},
		{"client_secret_basic", `{"client_name":"A",
 "redirect_uris":["https://a.example/cb"],
 "token_endpoint_auth_method":"client_secret_basic"}`,
			"invalid_client_metadata"},
		{"implicit grant", `{"client_name":"A",
 "redirect_uris":["https://a.example/cb"],"grant_types":["implicit"]}`,
			"invalid_client_metadata"},
		{"token response", `{"client_name":"A",
 "redirect_uris":["https://a.example/cb"],"response_types":["token"]}`,
			"invalid_client_metadata"},
		{"no name", `{"redirect_uris":["https://a.example/cb"]}`,
			"invalid_client_metadata"},
		{"bidi name", `{"client_name":"A\u202eB",
 "redirect_uris":["https://a.example/cb"]}`, "invalid_client_metadata"},
		{"long name", `{"client_name":"` + strings.Repeat("a", 101) + `",
 "redirect_uris":["https://a.example/cb"]}`, "invalid_client_metadata"},
		{"trailing data", goodBody + `{}`, "invalid_client_metadata"},
		{"not json", `nope`, "invalid_client_metadata"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clients, _, _ := newClients(t)
			recorder := post(clients, "192.0.2.1", tt.body)
			var got struct {
				Error       string `json:"error"`
				Description string `json:"error_description"`
			}
			_ = json.Unmarshal(recorder.Body.Bytes(), &got)
			if recorder.Code != http.StatusBadRequest || got.Error != tt.code ||
				got.Description == "" {
				t.Fatalf("status %d, body %s", recorder.Code, recorder.Body)
			}
			if cc := recorder.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control = %q", cc)
			}
		})
	}
}

func TestRegisterRateLimited(t *testing.T) {
	clients, _, now := newClients(t)
	for index := 1; index <= 10; index++ {
		if recorder := post(clients, "192.0.2.1",
			goodBody); recorder.Code != 201 {
			t.Fatalf("request %d: status %d", index, recorder.Code)
		}
	}
	answer := post(clients, "192.0.2.1", goodBody)
	if answer.Code != http.StatusTooManyRequests {
		t.Fatalf("the eleventh got %d", answer.Code)
	}
	if answer.Header().Get("Cache-Control") != "no-store" {
		t.Error("429 is cacheable")
	}
	if ra := answer.Header().Get("Retry-After"); ra != "60" {
		t.Errorf("Retry-After = %q, want 60", ra)
	}
	if recorder := post(clients, "192.0.2.2", goodBody); recorder.Code != 201 {
		t.Fatalf("another address got %d", recorder.Code)
	}
	*now = now.Add(61 * time.Second)
	if recorder := post(clients, "192.0.2.1", goodBody); recorder.Code != 201 {
		t.Fatalf("after a minute got %d", recorder.Code)
	}
}

func TestRegisterLimitsIPv6ByPrefix(t *testing.T) {
	clients, _, _ := newClients(t)
	for index := range 10 {
		addr := fmt.Sprintf("[2001:db8:1:2::%x]", index+1)
		if recorder := post(clients, addr, goodBody); recorder.Code != 201 {
			t.Fatalf("request %d: status %d", index, recorder.Code)
		}
	}
	if recorder := post(clients, "[2001:db8:1:2:ffff::1]",
		goodBody); recorder.Code != 429 {
		t.Fatalf("same /64 got %d, want 429", recorder.Code)
	}
	if recorder := post(clients, "[2001:db8:1:3::1]",
		goodBody); recorder.Code != 201 {
		t.Fatalf("another /64 got %d", recorder.Code)
	}
}

func TestLimiterIsBounded(t *testing.T) {
	clients, _, now := newClients(t)
	for index := range 5000 {
		clients.Allow(fmt.Sprintf("10.%d.%d.1", index/256, index%256), *now)
	}
	if count := clients.LimiterSize(); count != 4096 {
		t.Fatalf("%d keys held, want 4096", count)
	}
	// The newest keys survive; the oldest were evicted.
	for index := range 9 {
		if !clients.Allow("10.19.135.1", *now) {
			t.Fatalf("recent key lost its count after %d more", index)
		}
	}
	if clients.Allow("10.19.135.1", *now) {
		t.Fatal("the tenth hit was allowed")
	}
}

type failingPrune struct{ oauth.Store }

func (failingPrune) PruneClients(context.Context, time.Time) error {
	return errors.New("disk on fire")
}

func TestRegisterLogsPruneFailure(t *testing.T) {
	store, now := newStore(t), t0
	clients := oauth.NewClients(failingPrune{store}, oauth.NewFetcher(), 0,
		func() time.Time { return now })
	var buf bytes.Buffer
	clients.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))
	if recorder := post(clients, "192.0.2.1", goodBody); recorder.Code != 201 {
		t.Fatalf("status %d", recorder.Code)
	}
	if !strings.Contains(buf.String(), "disk on fire") {
		t.Fatalf("prune failure not logged: %q", buf.String())
	}
}

func TestRegisterPrunesHourly(t *testing.T) {
	clients, store, now := newClients(t)
	ctx := context.Background()
	stale := func(id string) {
		t.Helper()
		err := store.SaveClient(ctx, oauth.Client{ID: id, Name: "Old",
			Redirects:    []string{"https://o.example/cb"},
			RegisteredAt: t0.Add(-90 * 24 * time.Hour),
			UsedAt:       now.Add(-31 * 24 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
	}
	has := func(id string) bool {
		_, err := store.Client(ctx, id)
		return err == nil
	}
	stale("one")
	post(clients, "192.0.2.1", goodBody)
	if has("one") {
		t.Fatal("an unused client survived the first registration")
	}
	stale("two")
	*now = now.Add(30 * time.Minute)
	post(clients, "192.0.2.1", goodBody)
	if !has("two") {
		t.Fatal("pruned twice within the hour")
	}
	*now = now.Add(31 * time.Minute)
	post(clients, "192.0.2.1", goodBody)
	if has("two") {
		t.Fatal("not pruned after the hour")
	}
}

func TestResolve(t *testing.T) {
	ctx := context.Background()
	fetcher, base, _ := docServer(t, goodDoc)
	store := newStore(t)
	now := t0
	clients := oauth.NewClients(
		store,
		fetcher,
		0,
		func() time.Time { return now },
	)

	doc, err := clients.Resolve(ctx, base+"/client.json")
	if err != nil || !doc.Document || doc.Name != "Agent" {
		t.Fatalf("document client = %+v, %v", doc, err)
	}
	for _, id := range []string{"missing", "https://example.com", ""} {
		if _, err := clients.Resolve(ctx, id); !errors.Is(
			err,
			oauth.ErrNotFound,
		) {
			t.Errorf("Resolve(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

// registerThrough posts a registration as one proxy at 10.0.0.1 would
// forward it for visitor.
func registerThrough(
	mux *http.ServeMux, visitor, body string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/oauth/register",
		strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "10.0.0.1:443"
	request.Header.Set("X-Forwarded-For", visitor)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func mounted(t *testing.T, edits ...func(*oauth.Config)) *http.ServeMux {
	t.Helper()
	settings := config(t, "")
	for _, edit := range edits {
		edit(&settings)
	}
	server, err := oauth.New(settings)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	server.Mount(mux)
	return mux
}

func TestJunkRegistrationsDoNotSpendTheLimit(t *testing.T) {
	mux := mounted(t)
	for range 10 {
		registerThrough(mux, "203.0.113.66", "x")
	}
	got := registerThrough(mux, "198.51.100.7", goodBody)
	if got.Code != http.StatusCreated {
		t.Fatalf("after ten junk bodies from one address, another got "+
			"%d %s; want 201", got.Code, got.Body)
	}
}

func TestRegistrationOnCarlosCountsEachVisitor(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	mux := mounted(t)
	for range 10 {
		registerThrough(mux, "203.0.113.66", goodBody)
	}
	if got := registerThrough(mux, "203.0.113.66", goodBody); got.Code !=
		http.StatusTooManyRequests {
		t.Fatalf("the eleventh from one visitor got %d, want 429", got.Code)
	}
	if got := registerThrough(mux, "198.51.100.7", goodBody); got.Code !=
		http.StatusCreated {
		t.Fatalf("behind the CARLOS edge, another visitor got %d %s; "+
			"want 201", got.Code, got.Body)
	}
}

func TestRegistrationTrustsTheHopsItIsGiven(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	none := 0
	mux := mounted(t, func(settings *oauth.Config) {
		settings.TrustedProxyHops = &none
	})
	for range 10 {
		registerThrough(mux, "203.0.113.66", goodBody)
	}
	if got := registerThrough(mux, "198.51.100.7", goodBody); got.Code !=
		http.StatusTooManyRequests {
		t.Fatalf("with no hops trusted, another visitor behind the same "+
			"proxy got %d; want 429", got.Code)
	}
}

// Registration is anonymous and a client is kept 30 days, so what one
// request may store is bounded.
func TestRegisterRefusesLongRedirects(t *testing.T) {
	redirects := func(count, size int) string {
		uris := make([]string, count)
		for index := range uris {
			uri := fmt.Sprintf("https://agent.example/%d?", index)
			uris[index] = uri + strings.Repeat("a", size-len(uri))
		}
		body, _ := json.Marshal(map[string]any{
			"client_name": "Agent", "redirect_uris": uris,
		})
		return string(body)
	}
	tests := []struct {
		name        string
		count, size int
		want        int
	}{
		{"ten of 6 KiB", 10, 6300, http.StatusBadRequest},
		{"one of 5,000 bytes", 1, 5000, http.StatusBadRequest},
		{"ten of 410 bytes", 10, 410, http.StatusBadRequest},
		{"ten of 409 bytes", 10, 409, http.StatusCreated},
		{"one of 4,096 bytes", 1, 4096, http.StatusCreated},
	}
	for _, tt := range tests {
		clients, _, _ := newClients(t)
		got := post(clients, "192.0.2.1", redirects(tt.count, tt.size))
		if got.Code != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got.Code, tt.want)
		}
	}
}

// A registration is charged when its body has been read, not when it
// began: a slow body must not spend a slot that has since expired.
func TestRegistrationIsChargedWhenItsBodyArrives(t *testing.T) {
	clients, store, now := newClients(t)
	for range 10 {
		post(clients, "192.0.2.1", goodBody)
	}
	reader, writer := io.Pipe()
	reading := make(chan struct{})
	body := readSignal{Reader: reader, first: reading}
	request := httptest.NewRequest(http.MethodPost, "/oauth/register",
		&body)
	request.RemoteAddr = "192.0.2.1:4000"
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		clients.Register(recorder, request)
		close(done)
	}()
	<-reading
	*now = now.Add(61 * time.Second)
	_, _ = writer.Write([]byte(goodBody))
	_ = writer.Close()
	<-done
	if recorder.Code != http.StatusCreated {
		t.Fatalf("a body finished after the window passed got %d, "+
			"want 201", recorder.Code)
	}
	var answer struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &answer)
	client, err := store.Client(context.Background(), answer.ClientID)
	if err != nil || !client.RegisteredAt.Equal(*now) {
		t.Fatalf("registered at %v (%v), want %v",
			client.RegisteredAt, err, *now)
	}
}

// readSignal closes first when its first Read begins.
type readSignal struct {
	io.Reader
	first chan struct{}
	once  sync.Once
}

func (body *readSignal) Read(buffer []byte) (int, error) {
	body.once.Do(func() { close(body.first) })
	return body.Reader.Read(buffer)
}

func TestLimiterKeepsHitsInOrder(t *testing.T) {
	clients, _, now := newClients(t)
	clients.Allow("192.0.2.1", now.Add(30*time.Second))
	for range 9 {
		clients.Allow("192.0.2.1", *now)
	}
	// At 75 s the nine hits from 0 s have left the window, whatever
	// order they arrived in.
	if !clients.Allow("192.0.2.1", now.Add(75*time.Second)) {
		t.Fatal("hits that arrived out of order never expired")
	}
}
