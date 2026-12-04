package push

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestValidateMatchesPlatform is the platform's TestValidateRules table
// (carlos/platform internal/pushsubmit/proto_test.go), case for case: what
// the verb would answer 400 is refused here before a round trip, and what
// it takes goes.
func TestValidateMatchesPlatform(t *testing.T) {
	const live = "works.oficina.equipo.push-type.liveactivity"
	const upperID = "0A6F8C1E-6C1B-4B8E-9D3C-2F0A1B2C3D4E"
	fits := `{"a":   "` + strings.Repeat("x", maxPayload-8) + `"}`
	over := `{"a": "` + strings.Repeat("x", maxPayload-8+1) + `"}`
	type change func(*Notification)
	token := func(value string) change {
		return func(note *Notification) { note.Token = value }
	}
	kind := func(value string) change {
		return func(note *Notification) { note.PushType = value }
	}
	topic := func(value string) change {
		return func(note *Notification) { note.Topic = value }
	}
	id := func(value string) change {
		return func(note *Notification) { note.ID = value }
	}
	env := func(value string) change {
		return func(note *Notification) { note.Environment = value }
	}
	payload := func(value string) change {
		return func(note *Notification) { note.Payload = []byte(value) }
	}
	both := func(first, second change) change {
		return func(note *Notification) { first(note); second(note) }
	}
	priority := func(value int) change {
		return func(note *Notification) { note.Priority = value }
	}
	cases := []struct {
		name string
		mut  change
		ok   bool
	}{
		{"valid", func(*Notification) {}, true},
		{"background at 5", both(kind("background"), priority(5)), true},
		{"liveactivity", both(kind("liveactivity"), topic(live)), true},
		{"long upper-case token", token(strings.Repeat("AB", 512)), true},
		{"apns id", id("0a6f8c1e-6c1b-4b8e-9d3c-2f0a1b2c3d4e"), true},
		{"development", env("development"), true},
		{"empty token", token(""), false},
		{"odd-length token", token("abc"), false},
		{"non-hex token", token("zz"), false},
		{"token over the cap", token(strings.Repeat("ab", 513)), false},
		{"voip", kind("voip"), false},
		{"no push type", kind(""), false},
		{"background at 10", kind("background"), false},
		{"priority 1", priority(1), false},
		{"liveactivity without the suffix", kind("liveactivity"), false},
		{"the suffix on an alert", topic(live), false},
		{"topic not a bundle", topic("equipo"), false},
		{"topic with a slash", topic("works/oficina.equipo"), false},
		{"collapse id 65 bytes", func(note *Notification) {
			note.CollapseID = strings.Repeat("c", 65)
		}, false},
		{"upper-case apns id", id(upperID), false},
		{"apns id not a UUID", id("card-123"), false},
		{"sandbox", env("sandbox"), false},
		{"no payload", payload(""), false},
		{"payload an array", payload(`[1,2]`), false},
		{"payload null", payload(`null`), false},
		{"payload not JSON", payload(`{"a":`), false},
		{"payload 4097 compacted", payload(over), false},
		{"payload 4096 compacted", payload(fits), true},
	}
	for _, rule := range cases {
		note := goodNote()
		note.Topic = "works.oficina.equipo"
		rule.mut(&note)
		_, err := note.body()
		if (err == nil) != rule.ok {
			t.Errorf("%s: err = %v, want ok %v", rule.name, err, rule.ok)
		}
	}
}

// The payload reaches the verb as compacted, with <, > and & as they are:
// escaped, a payload that fits could grow past the platform's 4096.
func TestPayloadIsNotHTMLEscaped(t *testing.T) {
	note := goodNote()
	note.Payload = []byte(`{"aps": {"alert": "<b>a & b</b>"}}`)
	body, err := note.body()
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire["payload"]) != `{"aps":{"alert":"<b>a & b</b>"}}` {
		t.Fatalf("payload %s", wire["payload"])
	}
	// A payload of 4096 bytes of < still goes.
	angles := strings.Repeat("<", maxPayload-8)
	note.Payload = []byte(`{"a":"` + angles + `"}`)
	if _, err := note.body(); err != nil {
		t.Fatal(err)
	}
}

// NoRetry makes a platform 503 final, Retry-After and all.
func TestNoRetryReturns503AtOnce(t *testing.T) {
	fake := newFakeControl(t, fakeAnswer{
		status: 503, code: CodePusherUnavailable, retryAfter: "5"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	sender := Submit(fake.socket, fake.token, NoRetry())
	_, err := sender.Send(ctx, goodNote())
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Status != 503 ||
		refusal.Code != CodePusherUnavailable ||
		refusal.RetryAfter != 5*time.Second {
		t.Fatalf("err = %v", err)
	}
	if fake.requests() != 1 {
		t.Fatalf("requests = %d, want 1", fake.requests())
	}
}
