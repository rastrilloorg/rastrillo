package mail

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// refusingSMTP is an SMTP sender that fails the test if it dials.
func refusingSMTP(t *testing.T) *smtpSender {
	sender := SMTP("relay.example.com", "587", "app@example.com", "",
		"").(*smtpSender)
	sender.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("the sender dialled the relay")
		return nil, errDialled
	}
	return sender
}

// List HTML with no Body, or with an unsubscribe a provider cannot act
// on, is refused on both transports before anything is sent.
func TestListHTMLIsRefusedBeforeSending(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*ListMessage)
		want   string
	}{
		"no Body": {func(list *ListMessage) { list.Body = "" },
			"no Body"},
		"http unsubscribe":    {unsubscribe("http://example.com/u"), "https"},
		"mailto unsubscribe":  {unsubscribe("mailto:u@example.com"), "https"},
		"unsubscribe space":   {unsubscribe("https://x.com/u v"), "https"},
		"unsubscribe Unicode": {unsubscribe("https://exämple.com/u"), "ASCII"},
		"unsubscribe break": {unsubscribe("https://x.com/u\r\nBcc: v@x.com"),
			"control"},
	} {
		list := htmlList
		test.change(&list)
		fake := newFakeControl(t)
		senders := map[string]Sender{
			"smtp": refusingSMTP(t), "submit": fake.sender("app@example.com"),
		}
		for via, sender := range senders {
			err := SendList(context.Background(), sender, list)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("%s, %s: err = %v, want one naming %q", name, via,
					err, test.want)
			}
		}
		if fake.requests() != 0 {
			t.Errorf("%s: the platform was asked %d times", name,
				fake.requests())
		}
	}
}

func unsubscribe(address string) func(*ListMessage) {
	return func(list *ListMessage) { list.Unsubscribe = address }
}

// A relay that refuses list HTML is a refusal the caller can retry, a
// relay that hangs up after the message is a send in doubt, and the
// relay's own reply survives the wrapping, as for plain mail.
func TestListHTMLKeepsTheRelaysAnswer(t *testing.T) {
	for name, test := range map[string]struct {
		script          scriptedRelay
		sent, maybeSent bool
		code            int
	}{
		"451 after DATA":  {scriptedRelay{refuseData: true}, false, false, 451},
		"550 to RCPT":     {scriptedRelay{refuseRcpt: true}, false, false, 550},
		"hang-up at DATA": {scriptedRelay{dropAfterData: true}, false, true, 0},
		"hang-up at QUIT": {scriptedRelay{dropOnQuit: true}, true, false, 0},
	} {
		host, port := test.script.start(t)
		err := SendList(context.Background(),
			SMTP(host, port, "app@example.com", "", ""), htmlList)
		if test.sent {
			if err != nil {
				t.Errorf("%s: err = %v, want nil after the 250", name, err)
			}
			continue
		}
		if err == nil || errors.Is(err, ErrMaybeSent) != test.maybeSent {
			t.Errorf("%s: err = %v, want maybe sent %v", name, err,
				test.maybeSent)
		}
		var reply *textproto.Error
		if test.code != 0 && (!errors.As(err, &reply) ||
			reply.Code != test.code) {
			t.Errorf("%s: err = %v, want the relay's %d", name, err,
				test.code)
		}
	}
}

// The platform's refusal of list HTML is the typed SubmitError plain
// mail gets, for the one message it was sent.
func TestListHTMLKeepsThePlatformsAnswer(t *testing.T) {
	fake := newFakeControl(t, fakeAnswer{403, CodeFromNotAllowed, ""})
	err := SendList(context.Background(), fake.sender("app@example.com"),
		htmlList)
	var refusal *SubmitError
	if !errors.As(err, &refusal) || refusal.Code != CodeFromNotAllowed ||
		errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want the platform's FROM_NOT_ALLOWED", err)
	}
	if fake.requests() != 1 {
		t.Fatalf("requests = %d, want 1", fake.requests())
	}
	assertListAlternative(t, "refused submit", fake.raws[0])
}

// A wedged relay does not hold list HTML past the caller's deadline.
func TestListHTMLHonoursContextCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(),
		100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- SendList(ctx, SMTP(host, port, "app@example.com", "", ""),
			htmlList)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("SendList against a silent relay returned nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SendList ignored the context deadline")
	}
}

// Logged refuses list HTML rather than log it and report a newsletter
// sent, and logs nothing: plain list mail is logged as before.
func TestLoggedRefusesListHTML(t *testing.T) {
	listenOnLoopback(t)
	var buffer bytes.Buffer
	logged := Logged(slog.New(slog.NewTextHandler(&buffer, nil)))
	err := SendList(context.Background(), logged, htmlList)
	if !errors.Is(err, errListHTMLLogged) {
		t.Fatalf("err = %v, want errListHTMLLogged", err)
	}
	err = logged.(ListSender).SendList(context.Background(), htmlList)
	if !errors.Is(err, errListHTMLLogged) {
		t.Fatalf("SendList on Logged itself: %v", err)
	}
	if buffer.Len() != 0 {
		t.Errorf("Logged logged refused list HTML:\n%s", &buffer)
	}
	plain := htmlList
	plain.HTML = ""
	if err := SendList(context.Background(), logged, plain); err != nil {
		t.Fatalf("plain list mail through Logged: %v", err)
	}
	if !strings.Contains(buffer.String(), "NOT SENT") {
		t.Errorf("plain list mail was not logged:\n%s", &buffer)
	}
}
