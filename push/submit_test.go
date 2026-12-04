package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	deviceHex = "abcdef0123456789abcdef0123456789" // distinctive device token
	testID    = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	secretMsg = "SECRET-PAYLOAD-WORDS"
)

func goodNote() Notification {
	return Notification{
		Token:       deviceHex,
		Environment: "production",
		Topic:       "net.example.app",
		PushType:    "alert",
		Priority:    10,
		Payload:     []byte(`{"aps":{"alert":"` + secretMsg + `"}}`),
	}
}

// recordWaits replaces the 503 sleep so retries cost nothing, and
// returns the waits asked for.
func recordWaits(t *testing.T) *[]time.Duration {
	var waits []time.Duration
	previous := pushWait
	pushWait = func(ctx context.Context, wait time.Duration) error {
		waits = append(waits, wait)
		return ctx.Err()
	}
	t.Cleanup(func() { pushWait = previous })
	return &waits
}

func TestFromCarlosChoosesSubmitOnlyOnCarlosPush(t *testing.T) {
	env := map[string]string{
		"CARLOS_CONTROL_SOCKET": "/tmp/x.sock",
		"CARLOS_ADMIN_TOKEN":    "tok",
	}
	get := func(key string) string { return env[key] }
	for _, mode := range []string{"", "off", "SUBMIT", "apns"} {
		env[CarlosPushEnv] = mode
		sender, err := FromCarlos(get)
		if sender != nil || err != nil {
			t.Errorf("CARLOS_PUSH=%q: got (%v, %v), want (nil, nil)",
				mode, sender, err)
		}
	}
	env[CarlosPushEnv] = "submit"
	sender, err := FromCarlos(get)
	if err != nil || sender == nil {
		t.Fatalf("submit: got (%v, %v)", sender, err)
	}
}

func TestFromCarlosRefusesMissingSocketOrToken(t *testing.T) {
	const tokenValue = "the-secret-token-value"
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"socket", map[string]string{"CARLOS_ADMIN_TOKEN": tokenValue},
			"CARLOS_CONTROL_SOCKET"},
		{"token", map[string]string{"CARLOS_CONTROL_SOCKET": "/s"},
			"CARLOS_ADMIN_TOKEN"},
	}
	for _, tc := range cases {
		tc.env[CarlosPushEnv] = "submit"
		getenv := func(key string) string { return tc.env[key] }
		sender, err := FromCarlos(getenv)
		if sender != nil || err == nil ||
			!strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got (%v, %v), want an error naming %s",
				tc.name, sender, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), tokenValue) {
			t.Errorf("%s: error leaks the token", tc.name)
		}
	}
}

func TestSubmitSendsTheWire(t *testing.T) {
	fake := newFakeControl(t)
	note := goodNote()
	note.ID = testID
	note.CollapseID = "thread-1"
	note.Expiration = time.Unix(1893456000, 0)
	note.Payload = []byte("{ \"aps\": {\n \"alert\": \"hi\" } }")
	result, err := fake.sender().Send(context.Background(), note)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !result.Delivered() || result.APNsID != "apple-id" {
		t.Errorf("result = %+v", result)
	}
	got := fake.headers[0].Get("Authorization")
	if got != "Bearer "+fake.token {
		t.Errorf("Authorization = %q", got)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(fake.bodies[0], &wire); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"device_token": `"` + deviceHex + `"`,
		"topic":        `"net.example.app"`,
		"push_type":    `"alert"`,
		"priority":     `10`,
		"collapse_id":  `"thread-1"`,
		"expiration":   `1893456000`,
		"apns_id":      `"` + testID + `"`,
		"environment":  `"production"`,
		"payload":      `{"aps":{"alert":"hi"}}`,
	}
	if len(wire) != len(want) {
		t.Errorf("fields = %d, want %d: %s", len(wire), len(want),
			fake.bodies[0])
	}
	for key, value := range want {
		if string(wire[key]) != value {
			t.Errorf("%s = %s, want %s", key, wire[key], value)
		}
	}

	// Optionals are omitted when empty.
	_, err = fake.sender().Send(context.Background(), goodNote())
	if err != nil {
		t.Fatal(err)
	}
	wire = nil
	if err := json.Unmarshal(fake.bodies[1], &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"collapse_id", "expiration", "apns_id"} {
		if _, ok := wire[key]; ok {
			t.Errorf("%s present, want omitted", key)
		}
	}
}

func TestSubmitReadsTheTokenOnEverySend(t *testing.T) {
	fake := newFakeControl(t)
	sender := Submit(fake.socket, "")
	t.Setenv("CARLOS_ADMIN_TOKEN", "stale")
	_, err := sender.Send(context.Background(), goodNote())
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusUnauthorized {
		t.Fatalf("wrong token: %v, want 401 RefusalError", err)
	}
	t.Setenv("CARLOS_ADMIN_TOKEN", fake.token)
	if _, err := sender.Send(context.Background(), goodNote()); err != nil {
		t.Fatalf("rotated token: %v", err)
	}
}

func TestSubmitMapsEveryAnswer(t *testing.T) {
	apple := []struct {
		body string
		want Result
	}{
		{`{"status":200,"apns_id":"a1"}`, Result{Status: 200, APNsID: "a1"}},
		{`{"status":410,"apns_id":"a2","reason":"Unregistered",` +
			`"timestamp":1700000000123}`,
			Result{Status: 410, APNsID: "a2", Reason: "Unregistered",
				Timestamp: time.UnixMilli(1700000000123)}},
		{`{"status":400,"apns_id":"a3","reason":"BadDeviceToken"}`,
			Result{Status: 400, APNsID: "a3", Reason: "BadDeviceToken"}},
		{`{"status":429,"apns_id":"a4","reason":"TooManyRequests"}`,
			Result{Status: 429, APNsID: "a4", Reason: "TooManyRequests"}},
		{`{"status":500,"apns_id":"a5","reason":"InternalServerError"}`,
			Result{Status: 500, APNsID: "a5", Reason: "InternalServerError"}},
	}
	for _, tc := range apple {
		fake := newFakeControl(t, fakeAnswer{status: 200, body: tc.body})
		got, err := fake.sender().Send(context.Background(), goodNote())
		if err != nil {
			t.Errorf("%s: %v", tc.body, err)
			continue
		}
		if got != tc.want || !got.Timestamp.Equal(tc.want.Timestamp) {
			t.Errorf("%s: got %+v, want %+v", tc.body, got, tc.want)
		}
	}
	platform := []struct {
		status     int
		code       string
		retryAfter string
		retry      time.Duration
		temporary  bool
	}{
		{400, "BAD_REQUEST", "", 0, false},
		{400, "PAYLOAD_TOO_LARGE", "", 0, false},
		{403, "TOPIC_NOT_ALLOWED", "", 0, false},
		{403, "ENVIRONMENT_NOT_ARMED", "", 0, false},
		{403, "PAUSED", "", 0, false},
		{429, "RATE", "7", 7 * time.Second, true},
		{503, "PUSHER_UNAVAILABLE", "2", 2 * time.Second, true},
		{503, "APNS_UNAVAILABLE", "", 0, true},
	}
	recordWaits(t)
	for _, tc := range platform {
		fake := newFakeControl(t, fakeAnswer{status: tc.status, code: tc.code,
			retryAfter: tc.retryAfter})
		_, err := fake.sender().Send(context.Background(), goodNote())
		var refusal *RefusalError
		if !errors.As(err, &refusal) {
			t.Errorf("%s: got %v, want a RefusalError", tc.code, err)
			continue
		}
		if refusal.Status != tc.status || refusal.Code != tc.code ||
			refusal.RetryAfter != tc.retry ||
			refusal.Temporary() != tc.temporary ||
			!strings.Contains(refusal.Error(), tc.code) {
			t.Errorf("%s: got %+v (%v)", tc.code, refusal, refusal)
		}
	}
}

func TestGone(t *testing.T) {
	cases := []struct {
		status int
		reason string
		want   bool
	}{
		{410, "Unregistered", true},
		{410, "ExpiredToken", true},
		{410, "", true},
		{400, "BadDeviceToken", true},
		{400, "DeviceTokenNotForTopic", true},
		{400, "BadTopic", false},
		{400, "PayloadEmpty", false},
		{200, "", false},
		{429, "TooManyRequests", false},
		{500, "BadDeviceToken", false},
	}
	for _, tc := range cases {
		result := Result{Status: tc.status, Reason: tc.reason}
		if got := result.Gone(); got != tc.want {
			t.Errorf("%d %q: Gone = %v, want %v",
				tc.status, tc.reason, got, tc.want)
		}
	}
	if !(Result{Status: 200}).Delivered() || (Result{Status: 410}).Delivered() {
		t.Error("Delivered is wrong")
	}
}

func TestSubmitRetries503HonoursRetryAfter(t *testing.T) {
	waits := recordWaits(t)
	fake := newFakeControl(t,
		fakeAnswer{status: 503, code: "PUSHER_UNAVAILABLE", retryAfter: "3"},
		fakeAnswer{status: 503, code: "APNS_UNAVAILABLE"},
		fakeAnswer{status: 200},
	)
	result, err := fake.sender().Send(context.Background(), goodNote())
	if err != nil || !result.Delivered() {
		t.Fatalf("got (%+v, %v)", result, err)
	}
	if fake.requests() != 3 {
		t.Errorf("requests = %d, want 3", fake.requests())
	}
	if len(*waits) != 2 || (*waits)[0] != 3*time.Second ||
		(*waits)[1] != time.Second {
		t.Errorf("waits = %v, want [3s 1s]", *waits)
	}

	// At most two retries.
	fake = newFakeControl(t,
		fakeAnswer{status: 503, code: "PUSHER_UNAVAILABLE"})
	_, err = fake.sender().Send(context.Background(), goodNote())
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Status != 503 {
		t.Fatalf("got %v, want a 503 RefusalError", err)
	}
	if fake.requests() != 3 {
		t.Errorf("requests = %d, want 3", fake.requests())
	}

	// A wait that would pass the deadline is not taken.
	*waits = nil
	fake = newFakeControl(t, fakeAnswer{status: 503, code: "PUSHER_UNAVAILABLE",
		retryAfter: "60"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = fake.sender().Send(ctx, goodNote())
	if !errors.As(err, &refusal) || fake.requests() != 1 || len(*waits) != 0 {
		t.Errorf("past deadline: err=%v requests=%d waits=%v", err,
			fake.requests(), *waits)
	}
}

func TestSubmitNeverRetries429(t *testing.T) {
	recordWaits(t)
	fake := newFakeControl(t, fakeAnswer{status: 429, code: "RATE",
		retryAfter: "1"}, fakeAnswer{status: 200})
	_, err := fake.sender().Send(context.Background(), goodNote())
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Status != 429 {
		t.Fatalf("got %v, want a 429 RefusalError", err)
	}
	if fake.requests() != 1 {
		t.Errorf("requests = %d, want 1", fake.requests())
	}
}

func TestSubmitNeverRetriesAppleAnswers(t *testing.T) {
	recordWaits(t)
	for _, status := range []int{500, 503, 429, 410} {
		fake := newFakeControl(t, fakeAnswer{status: 200,
			body: fmt.Sprintf(
				`{"status":%d,"apns_id":"x","reason":"R"}`, status)},
			fakeAnswer{status: 200})
		result, err := fake.sender().Send(context.Background(), goodNote())
		if err != nil || result.Status != status {
			t.Errorf("%d: got (%+v, %v)", status, result, err)
		}
		if fake.requests() != 1 {
			t.Errorf("%d: requests = %d, want 1", status, fake.requests())
		}
	}
}

func TestSubmitLimitsRequestsInFlight(t *testing.T) {
	fake := newFakeControl(t)
	fake.hold = make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fake.sender().Send(context.Background(), goodNote())
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		fake.mutex.Lock()
		note := fake.inFlight
		fake.mutex.Unlock()
		if note >= 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(fake.hold)
	wg.Wait()
	if fake.peak != 4 {
		t.Errorf("peak in flight = %d, want 4", fake.peak)
	}
}

func TestValidateRefusesBeforeRoundTrip(t *testing.T) {
	long := strings.Repeat("a", 1026)
	cases := []struct {
		name   string
		change func(*Notification)
	}{
		{"empty token", func(note *Notification) { note.Token = "" }},
		{"odd token", func(note *Notification) { note.Token = "abc" }},
		{"non-hex token", func(note *Notification) { note.Token = "zz" }},
		{"long token", func(note *Notification) { note.Token = long }},
		{"liveactivity on plain topic", func(note *Notification) {
			note.PushType = "liveactivity"
		}},
		{"alert on liveactivity topic", func(note *Notification) {
			note.Topic = "net.example.app.push-type.liveactivity"
		}},
		{"unknown push type", func(note *Notification) {
			note.PushType = "voip"
		}},
		{"priority 7", func(note *Notification) { note.Priority = 7 }},
		{"priority 0", func(note *Notification) { note.Priority = 0 }},
		{"background priority 10", func(note *Notification) {
			note.PushType = "background"
		}},
		{"long collapse id", func(note *Notification) {
			note.CollapseID = strings.Repeat("c", 65)
		}},
		{"uppercase id", func(note *Notification) {
			note.ID = strings.ToUpper(testID)
		}},
		{"short id", func(note *Notification) { note.ID = "123" }},
		{"bad environment", func(note *Notification) {
			note.Environment = "sandbox"
		}},
		{"empty environment", func(note *Notification) {
			note.Environment = ""
		}},
		{"payload not json", func(note *Notification) {
			note.Payload = []byte("nope")
		}},
		{"payload array", func(note *Notification) {
			note.Payload = []byte("[1]")
		}},
		{"payload empty", func(note *Notification) { note.Payload = nil }},
		{"payload too large", func(note *Notification) {
			note.Payload = []byte(`{"a":"` + strings.Repeat("x", 4096) + `"}`)
		}},
	}
	fake := newFakeControl(t)
	for _, tc := range cases {
		note := goodNote()
		tc.change(&note)
		_, err := fake.sender().Send(context.Background(), note)
		if err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
	if fake.requests() != 0 {
		t.Errorf("requests = %d, want 0", fake.requests())
	}
	// Boundaries that are fine.
	ok := goodNote()
	ok.Token = strings.Repeat("ab", 512)
	ok.CollapseID = strings.Repeat("c", 64)
	ok.PushType, ok.Priority = "background", 5
	ok.Payload = []byte(`{"aps":{"content-available":1}}`)
	if _, err := fake.sender().Send(context.Background(), ok); err != nil {
		t.Errorf("boundary: %v", err)
	}
	la := goodNote()
	la.PushType = "liveactivity"
	la.Topic = "net.example.app.push-type.liveactivity"
	if _, err := fake.sender().Send(context.Background(), la); err != nil {
		t.Errorf("liveactivity: %v", err)
	}
}

func TestUnconfirmed200(t *testing.T) {
	for _, body := range []string{``, `{}`, `{"apns_id":"x"}`, `not json`,
		`{"status":"200"}`,
		`{"status":200,"x":"` + strings.Repeat("y", 5000) + `"}`} {
		fake := newFakeControl(t, fakeAnswer{status: 200, body: body},
			fakeAnswer{status: 200})
		if body == "" {
			fake.answers[0].body = " "
		}
		_, err := fake.sender().Send(context.Background(), goodNote())
		if !errors.Is(err, ErrUnconfirmed) {
			t.Errorf("%.20q: got %v, want ErrUnconfirmed", body, err)
		}
		if fake.requests() != 1 {
			t.Errorf("%.20q: requests = %d, want 1 (no retry)", body,
				fake.requests())
		}
	}
}

func TestNeverLogsTokenOrPayload(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
		Level: slog.LevelDebug}))
	note := goodNote()
	note.ID, note.CollapseID = testID, "c1"
	result, err := (Logged{Logger: logger}).Send(context.Background(), note)
	if err != nil || result.Status != 200 || result.APNsID != testID {
		t.Fatalf("Logged = (%+v, %v)", result, err)
	}
	out := buf.String()
	for _, want := range []string{testID, "net.example.app", "alert", "c1",
		"production"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q: %s", want, out)
		}
	}
	// A nil logger must not panic.
	(Logged{}).Send(context.Background(), note)

	var errs []string
	collect := func(err error) {
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	// Validation failures, including a payload that is not JSON and one
	// that is too large.
	fake := newFakeControl(t)
	for _, change := range []func(*Notification){
		func(note *Notification) { note.Payload = []byte(secretMsg + " {") },
		func(note *Notification) {
			long := strings.Repeat("x", 5000)
			note.Payload = []byte(`{"a":"` + secretMsg + long + `"}`)
		},
		func(note *Notification) {
			note.Payload = []byte(`["` + secretMsg + `"]`)
		},
		func(note *Notification) { note.Token = deviceHex + "zz" },
		func(note *Notification) { note.Token = deviceHex[:len(deviceHex)-1] },
		func(note *Notification) { note.Priority = 3 },
		func(note *Notification) { note.ID = deviceHex },
		func(note *Notification) { note.Topic = deviceHex },
		func(note *Notification) { note.Environment = deviceHex },
	} {
		note := goodNote()
		change(&note)
		_, err := fake.sender().Send(context.Background(), note)
		collect(err)
	}
	// Platform refusals, unconfirmed answers, and a dead socket.
	recordWaits(t)
	for _, answer := range []fakeAnswer{
		{status: 400, code: "BAD_REQUEST"},
		{status: 503, code: "APNS_UNAVAILABLE", retryAfter: "1"},
		{status: 401},
		{status: 200, body: `{"echo":"` + deviceHex + secretMsg + `"}`},
		{status: 200, body: deviceHex + secretMsg},
	} {
		other := newFakeControl(t, answer)
		_, err := other.sender().Send(context.Background(), goodNote())
		collect(err)
	}
	missing := Submit("/nonexistent/sock", "t")
	_, err = missing.Send(context.Background(), goodNote())
	collect(err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = newFakeControl(t).sender().Send(ctx, goodNote())
	collect(err)

	if len(errs) < 14 {
		t.Fatalf("only %d error paths exercised", len(errs))
	}
	for _, text := range append(errs, out) {
		for _, secret := range []string{deviceHex, secretMsg} {
			if strings.Contains(text, secret) {
				t.Errorf("%q leaks %q", text, secret)
			}
		}
	}
}
