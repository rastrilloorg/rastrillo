package mail

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// oldWrapper is a wrapper written before list HTML: it passes list mail
// on by rebuilding the message from the fields it knew, and so drops
// HTML without an error.
type oldWrapper struct {
	inner  ListSender
	called *bool
}

func (wrapper oldWrapper) Send(
	ctx context.Context, to, subject, body string,
) error {
	return wrapper.inner.Send(ctx, to, subject, body)
}

func (wrapper oldWrapper) SendList(
	ctx context.Context, list ListMessage,
) error {
	*wrapper.called = true
	return wrapper.inner.SendList(ctx, ListMessage{To: list.To,
		Subject: list.Subject, Body: list.Body, ListID: list.ListID,
		Unsubscribe: list.Unsubscribe, MessageID: list.MessageID,
		ReplyTo: list.ReplyTo})
}

// newWrapper passes HTML through and says so.
type newWrapper struct{ oldWrapper }

func (wrapper newWrapper) SendList(
	ctx context.Context, list ListMessage,
) error {
	*wrapper.called = true
	return wrapper.inner.SendList(ctx, list)
}

func (wrapper newWrapper) SendsListHTML() bool {
	return SendsListHTML(wrapper.inner)
}

// loggedWrapper is newWrapper around Logged, forwarding Delivers too.
type loggedWrapper struct{ newWrapper }

func (wrapper loggedWrapper) Delivers() bool {
	return IsConfigured(wrapper.inner)
}

// A wrapper that has not said it passes HTML on is refused list HTML
// before it is called, rather than handed a newsletter it would send
// without its layout and report sent. Plain list mail reaches it.
func TestSendListRefusesListHTMLToAWrapperThatHasNotSaid(t *testing.T) {
	fake := newFakeControl(t)
	called := false
	wrapper := oldWrapper{fake.sender("app@example.com").(ListSender),
		&called}
	err := SendList(context.Background(), wrapper, htmlList)
	if err == nil || !strings.Contains(err.Error(), "SendsListHTML") {
		t.Fatalf("err = %v, want a refusal naming SendsListHTML", err)
	}
	if called || fake.requests() != 0 {
		t.Fatalf("the wrapper was called (%v), %d requests", called,
			fake.requests())
	}
	plain := htmlList
	plain.HTML = ""
	if err := SendList(context.Background(), wrapper, plain); err != nil {
		t.Fatalf("plain list mail through the wrapper: %v", err)
	}
	if !called || fake.requests() != 1 {
		t.Fatalf("plain list mail: wrapper called %v, %d requests", called,
			fake.requests())
	}
}

func TestAWrapperThatSaysSoSendsListHTML(t *testing.T) {
	inner, received := listRelay(t, "app@example.com")
	called := false
	wrapper := newWrapper{oldWrapper{inner, &called}}
	if err := SendList(context.Background(), wrapper, htmlList); err != nil {
		t.Fatalf("SendList: %v", err)
	}
	if !called {
		t.Fatal("SendList skipped the wrapper")
	}
	assertListAlternative(t, "wrapped smtp", received())
}

// Checking just the outer wrapper's method set would let the inner
// wrapper lose the HTML despite the explicit negative answer.
func TestSendListHonoursAWrapperThatDeclinesHTML(t *testing.T) {
	called := false
	inner := oldWrapper{refusingSMTP(t), &called}
	outer := newWrapper{oldWrapper{inner, &called}}
	err := SendList(t.Context(), outer, htmlList)
	if called || err == nil || !strings.Contains(err.Error(), "SendsListHTML") {
		t.Fatalf("err = %v, wrapper called %v, want refusal before dispatch",
			err, called)
	}
}

// A wrapper around Logged that forwards both answers is refused list
// HTML as Logged is, before it is called.
func TestAWrapperAroundLoggedIsRefusedListHTML(t *testing.T) {
	called := false
	inner := Logged(slog.New(slog.DiscardHandler)).(ListSender)
	wrapper := loggedWrapper{newWrapper{oldWrapper{inner, &called}}}
	err := SendList(context.Background(), wrapper, htmlList)
	if !errors.Is(err, errListHTMLLogged) || called {
		t.Fatalf("err = %v, called %v; want errListHTMLLogged uncalled",
			err, called)
	}
}

func TestSendsListHTML(t *testing.T) {
	logged := Logged(slog.New(slog.DiscardHandler))
	called := false
	for name, test := range map[string]struct {
		sender Sender
		want   bool
	}{
		"SMTP":   {SMTP("relay.example.com", "", "a@x.com", "", ""), true},
		"Submit": {Submit("/unused.sock", "token", "a@x.com"), true},
		"Logged": {logged, false},
		"a Sender": {senderFunc(func(context.Context, string, string,
			string) error {
			return nil
		}), false},
		"an old wrapper": {oldWrapper{SMTP("relay.example.com", "",
			"a@x.com", "", "").(ListSender), &called}, false},
		"a new wrapper around Logged": {newWrapper{oldWrapper{
			logged.(ListSender), &called}}, false},
	} {
		if got := SendsListHTML(test.sender); got != test.want {
			t.Errorf("SendsListHTML(%s) = %v, want %v", name, got,
				test.want)
		}
	}
}

// List HTML with no Body is refused by SendList itself, so a wrapper
// that says it sends HTML is not called with it.
func TestSendListRefusesListHTMLWithoutBodyBeforeAWrapper(t *testing.T) {
	called := false
	wrapper := newWrapper{oldWrapper{refusingSMTP(t), &called}}
	list := htmlList
	list.Body = ""
	err := SendList(context.Background(), wrapper, list)
	if !errors.Is(err, errNoBody) || called {
		t.Fatalf("err = %v, called %v; want errNoBody uncalled", err,
			called)
	}
}

// A wrapper that queues mail as JSON can replace invalid bytes with
// U+FFFD before the transport ever sees the original strings.
func TestSendListRefusesInvalidUTF8BeforeAWrapper(t *testing.T) {
	for _, field := range []string{"Body", "HTML"} {
		list := htmlList
		if field == "Body" {
			list.Body = "caf\xe9"
		} else {
			list.HTML = "caf\xe9"
		}
		called := false
		wrapper := newWrapper{oldWrapper{refusingSMTP(t), &called}}
		err := SendList(context.Background(), wrapper, list)
		if called {
			t.Errorf("the wrapper received invalid UTF-8 in %s", field)
		}
		want := field + " is not UTF-8"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want a UTF-8 refusal naming %s", err, field)
		}
	}
}
