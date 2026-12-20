package mail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func refusingSMTP(t *testing.T) *smtpSender {
	sender := SMTP("relay.example.com", "587", "app@example.com", "",
		"").(*smtpSender)
	sender.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("the sender dialled the relay")
		return nil, errDialled
	}
	return sender
}

// A network error would hide whether local validation ran.
func TestListHTMLIsRefusedBeforeSending(t *testing.T) {
	for name, test := range map[string]struct {
		change        func(*ListMessage)
		start, reason string
	}{
		"no Body": {func(list *ListMessage) { list.Body = "" },
			"list message", "has HTML but no Body"},
		"Body not UTF-8": {func(list *ListMessage) { list.Body = "caf\xe9" },
			"list message Body", "is not UTF-8"},
		"HTML not UTF-8": {func(list *ListMessage) { list.HTML = "caf\xe9" },
			"list message HTML", "is not UTF-8"},
		"To not ASCII": {func(list *ListMessage) {
			list.To = "josé@example.com"
		}, "recipient", "is not an ASCII address"},
		"To with a name": {func(list *ListMessage) {
			list.To = "Who <who@example.com>"
		}, "recipient", "has a display name"},
		"Reply-To mailbox": {func(list *ListMessage) {
			list.ReplyTo = "Editor <josé@example.com>"
		}, "Reply-To", "is not an ASCII address"},
		"List-Id": {func(list *ListMessage) {
			list.ListID = "nouvelles.équipe.example"
		}, "List-Id", "is not ASCII"},
		"Message-Id": {func(list *ListMessage) {
			list.MessageID = "numéro-4@example.com"
		}, "Message-Id", "is not ASCII"},
		"unfoldable Reply-To": {func(list *ListMessage) {
			list.ReplyTo = "É <" + strings.Repeat("a", 984) + "@example.com>"
		}, "shorten the Reply-To address;",
			"its header line has 999 characters and the limit is 998"},
		"unfoldable URL": {unsubscribe(leave + strings.Repeat("x", 999)),
			"shorten the List-Unsubscribe URL;", "the limit is 998"},
		"http unsubscribe": {unsubscribe("http://example.com/u"),
			"unsubscribe", "is not an https URL"},
		"mailto unsubscribe": {unsubscribe("mailto:u@example.com"),
			"unsubscribe", "is not an https URL"},
		"unsubscribe space": {unsubscribe("https://x.com/u v"),
			"unsubscribe", "is not an https URL"},
		"unsubscribe Unicode": {unsubscribe("https://exämple.com/u"),
			"List-Unsubscribe", "is not ASCII"},
		"unsubscribe break": {unsubscribe("https://x.com/u\r\nBcc: v@x.com"),
			"List-Unsubscribe", "holds control character"},
	} {
		list := htmlList
		test.change(&list)
		fake := newFakeControl(t)
		senders := map[string]Sender{
			"smtp": refusingSMTP(t), "submit": fake.sender("app@example.com"),
		}
		ctx := context.Background()
		check := func(via string, err error) {
			t.Helper()
			prefix := "rastrillo/mail: " + test.start + " "
			if err == nil || !strings.HasPrefix(err.Error(), prefix) ||
				!strings.Contains(err.Error(), test.reason) {
				t.Errorf("%s, %s: err = %v, want %q and %q", name, via,
					err, test.start, test.reason)
			}
		}
		for via, sender := range senders {
			check(via, SendList(ctx, sender, list))
			check(via+" direct", sender.(ListSender).SendList(ctx, list))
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

func scriptedListRelay(
	t *testing.T, script scriptedRelay,
) (Sender, <-chan []byte) {
	t.Helper()
	received := make(chan []byte, 1)
	script.received = received
	host, port := script.start(t)
	return SMTP(host, port, "app@example.com", "", ""), received
}

func assertRelayGotListHTML(t *testing.T, received <-chan []byte) {
	t.Helper()
	select {
	case raw := <-received:
		assertListAlternative(t, "smtp", raw)
	case <-time.After(5 * time.Second):
		t.Fatal("the relay never received the end of DATA")
	}
}

// Retrying a lost DATA reply could send two newsletters. A failure at
// QUIT is later, when the relay has already accepted the message.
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
		sender, received := scriptedListRelay(t, test.script)
		err := SendList(t.Context(), sender, htmlList)
		if !test.script.refuseRcpt {
			assertRelayGotListHTML(t, received)
		} else if len(received) != 0 {
			t.Error("the relay received DATA after refusing RCPT")
		}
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

func TestListHTMLKeepsThePlatformsAnswer(t *testing.T) {
	fake := newFakeControl(t, fakeAnswer{403, CodeFromNotAllowed, ""})
	err := SendList(context.Background(), fake.sender("app@example.com"),
		htmlList)
	var refusal *SubmitError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusForbidden ||
		refusal.Code != CodeFromNotAllowed || refusal.Temporary() ||
		errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want the platform's FROM_NOT_ALLOWED", err)
	}
	if fake.requests() != 1 {
		t.Fatalf("requests = %d, want 1", fake.requests())
	}
	assertListAlternative(t, "refused submit", fake.raws[0])
}

// A retry after a 503 must repeat the original envelope. Rebuilding
// the MIME body would give the same Message-Id a different boundary.
func TestListHTMLRetriesTheSameMessageAfterA503(t *testing.T) {
	fastBackoff(t)
	fake := newFakeControl(t,
		fakeAnswer{503, CodeMailerUnavailable, ""},
		fakeAnswer{status: http.StatusOK})
	err := SendList(t.Context(), fake.sender("app@example.com"), htmlList)
	if err != nil || fake.requests() != 2 {
		t.Fatalf("SendList = %v after %d requests", err, fake.requests())
	}
	first, retry := fake.received[0], fake.received[1]
	if first.From != retry.From || len(first.To) != 1 || len(retry.To) != 1 ||
		first.To[0] != retry.To[0] || first.Raw != retry.Raw {
		t.Error("the retry changed the envelope or MIME message")
	}
	assertListAlternative(t, "retried submit", fake.raws[1])
}

func TestListHTMLHonoursContextCancellation(t *testing.T) {
	t.Run("during EHLO", cancelListDuringGreeting)
	t.Run("awaiting DATA reply", cancelListAfterData)
}

// Wait for EHLO so cancellation has to interrupt an established
// connection, well before the default socket deadline.
func cancelListDuringGreeting(t *testing.T) {
	client, relay := net.Pipe()
	defer client.Close()
	defer relay.Close()
	if err := relay.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sender := SMTP("127.0.0.1", "", "app@example.com", "", "").(*smtpSender)
	sender.dial = func(context.Context, string, string) (net.Conn, error) {
		return client, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := sendListInFlight(ctx, sender)
	if _, err := io.WriteString(relay, "220 fake ESMTP\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(relay).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "EHLO ") {
		t.Fatalf("waiting for EHLO: %q, %v", line, err)
	}
	cancel()
	err = listSendResult(t, done)
	if !errors.Is(err, io.ErrClosedPipe) || errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want the connection closed before DATA", err)
	}
}

// Keep the socket open so only cancellation can interrupt the wait
// for a reply after the relay has received both parts.
func cancelListAfterData(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	sender, received := scriptedListRelay(t, scriptedRelay{holdReply: hold})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := sendListInFlight(ctx, sender)
	assertRelayGotListHTML(t, received)
	cancel()
	if err := listSendResult(t, done); !errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want ErrMaybeSent after DATA", err)
	}
}

func TestSubmittedListHTMLCancelledAfterWriteMaybeSent(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, done := pendingListSubmission(t, ctx)
	cancel()
	err := listSendResult(t, done)
	if !errors.Is(err, ErrMaybeSent) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrMaybeSent and context.Canceled", err)
	}
}

func TestSubmittedListHTMLDroppedAfterWriteMaybeSent(t *testing.T) {
	conn, done := pendingListSubmission(t, t.Context())
	conn.Close()
	if err := listSendResult(t, done); !errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want ErrMaybeSent", err)
	}
}

func TestListHTMLPastItsDeadlineIsNotInDoubt(t *testing.T) {
	fake := newFakeControl(t)
	smtp, received := scriptedListRelay(t, scriptedRelay{})
	senders := map[string]Sender{
		"smtp": smtp, "submit": fake.sender("app@example.com"),
	}
	past := time.Now().Add(-time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), past)
	defer cancel()
	for via, sender := range senders {
		err := SendList(ctx, sender, htmlList)
		if !errors.Is(err, context.DeadlineExceeded) ||
			errors.Is(err, ErrMaybeSent) {
			t.Errorf("%s: err = %v, want the expired deadline alone", via, err)
		}
	}
	if len(received) != 0 || fake.requests() != 0 {
		t.Fatal("a message arrived despite the expired deadline")
	}
	// The expired attempt cannot send DATA. Retry the same message
	// with a fresh context to catch a sender dropping the HTML.
	for via, sender := range senders {
		if err := SendList(t.Context(), sender, htmlList); err != nil {
			t.Fatalf("%s retry: %v", via, err)
		}
	}
	assertRelayGotListHTML(t, received)
	if fake.requests() != 1 {
		t.Fatalf("the platform received %d messages, want one", fake.requests())
	}
	assertListAlternative(t, "submit retry", fake.raws[0])
}

func sendListInFlight(ctx context.Context, sender Sender) <-chan error {
	done := make(chan error, 1)
	go func() { done <- SendList(ctx, sender, htmlList) }()
	return done
}

func listSendResult(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("SendList did not return after the interruption")
		return nil
	}
}

// Wait for the complete POST before interrupting the client. A failure
// during the write would leave no doubt about delivery.
func pendingListSubmission(
	t *testing.T, ctx context.Context,
) (net.Conn, <-chan error) {
	t.Helper()
	dir, err := os.MkdirTemp("", "mailsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{
		Net: "unix", Name: socket,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	end := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	done := sendListInFlight(ctx, Submit(socket, "token", "app@example.com"))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetReadDeadline(end); err != nil {
		t.Fatal(err)
	}
	request, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil {
		t.Fatal(err)
	}
	defer request.Body.Close()
	_, raw, ok := platformEnvelope(httptest.NewRecorder(), request)
	if !ok {
		t.Fatal("the platform could not read the envelope")
	}
	assertListAlternative(t, "pending submit", raw)
	return conn, done
}

// Refusing HTML must also keep the subscriber's address out of the log.
func TestLoggedRefusesListHTML(t *testing.T) {
	listenOnLoopback(t)
	var buffer bytes.Buffer
	logged := Logged(slog.New(slog.NewTextHandler(&buffer, nil)))
	err := SendList(context.Background(), logged, htmlList)
	if !errors.Is(err, errListHTMLUnconfigured) {
		t.Fatalf("err = %v, want errListHTMLUnconfigured", err)
	}
	err = logged.(ListSender).SendList(context.Background(), htmlList)
	if !errors.Is(err, errListHTMLUnconfigured) {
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
