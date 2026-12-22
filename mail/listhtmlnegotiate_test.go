package mail

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// Copying only the fields known to an old wrapper silently loses HTML.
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

type loggedWrapper struct{ newWrapper }

func (wrapper loggedWrapper) Delivers() bool {
	return IsConfigured(wrapper.inner)
}

// A wrapper can support both parts even while delivery is disabled.
type pausedListSender struct{ newWrapper }

func (pausedListSender) Delivers() bool { return false }

func TestListHTMLDoesNotMistakeAPausedSenderForLogged(t *testing.T) {
	called := false
	wrapper := newWrapper{oldWrapper{refusingSMTP(t), &called}}
	sender := pausedListSender{wrapper}
	if !SendsListHTML(sender) || IsConfigured(sender) {
		t.Fatal("expected HTML support with delivery disabled")
	}
	err := SendList(t.Context(), sender, htmlList)
	if called || err == nil || strings.Contains(err.Error(), "Logged") ||
		!strings.Contains(err.Error(), "not configured") ||
		!strings.Contains(err.Error(), "configure SMTP") ||
		!strings.Contains(err.Error(), "on CARLOS run `carlos email enable`") {
		t.Fatalf("called %v, err = %v, want a configuration error",
			called, err)
	}
}

// Existing wrappers must still work for plain newsletters.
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

func TestAWrapperAroundLoggedIsRefusedListHTML(t *testing.T) {
	called := false
	inner := Logged(slog.New(slog.DiscardHandler)).(ListSender)
	wrapper := loggedWrapper{newWrapper{oldWrapper{inner, &called}}}
	err := SendList(context.Background(), wrapper, htmlList)
	if !errors.Is(err, errListHTMLUnconfigured) || called {
		t.Fatalf("err = %v, called %v; want refusal before dispatch",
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
