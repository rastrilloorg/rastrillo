package mail

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"
)

// ListHTMLSender reports whether a ListSender preserves ListMessage.HTML.
// An older wrapper may rebuild the message from the fields it knows and
// discard HTML without an error.
type ListHTMLSender interface {
	ListSender
	SendsListHTML() bool
}

// SendsListHTML reports whether sender says it delivers ListMessage.HTML.
// Check IsConfigured separately because a sender can support HTML even
// when delivery is disabled.
func SendsListHTML(sender Sender) bool {
	html, ok := sender.(ListHTMLSender)
	return ok && html.SendsListHTML()
}

func listHTMLRefusal(sender Sender, list ListMessage) error {
	if err := checkListParts(list); err != nil {
		return err
	}
	switch {
	case !IsConfigured(sender):
		return errListHTMLUnconfigured
	case !SendsListHTML(sender):
		return fmt.Errorf("rastrillo/mail: %T does not support HTML "+
			"list mail; pass HTML through SendList and implement "+
			"SendsListHTML() bool, or clear ListMessage.HTML", sender)
	}
	return nil
}

func (sender *smtpSender) SendsListHTML() bool { return true }

func (sender *submitSender) SendsListHTML() bool { return true }

// Without Body a text-only client would show a blank newsletter.
var errNoBody = errors.New("rastrillo/mail: list message has HTML but " +
	"no Body; set Body to the plain-text version of the message")

// A custom sender can also report that delivery is disabled. Returning
// nil would mark its newsletter as delivered.
var errListHTMLUnconfigured = errors.New("rastrillo/mail: this sender " +
	"is not configured to deliver mail, so it cannot send HTML list mail; " +
	"configure SMTP, or on CARLOS run `carlos email enable`")

// A wrapper can replace invalid bytes when it queues a message as JSON.
// Check before dispatch and again inside each transport for direct calls.
func checkListParts(list ListMessage) error {
	if list.Body == "" {
		return errNoBody
	}
	for _, field := range []struct{ name, text string }{
		{"Body", list.Body}, {"HTML", list.HTML},
	} {
		if !utf8.ValidString(field.text) {
			return fmt.Errorf("rastrillo/mail: list message %s is "+
				"not UTF-8; convert it to UTF-8 before sending", field.name)
		}
	}
	return nil
}

func listAlternative(list ListMessage) (*part, error) {
	if err := checkListParts(list); err != nil {
		return nil, err
	}
	return alternative(Message{Text: list.Body, HTML: list.HTML})
}

// Keep MIME header encoding off SMTP's plain path so existing list
// mail retains its original headers and envelope.
func (sender *smtpSender) sendListHTML(
	ctx context.Context, list ListMessage,
) error {
	body, err := listAlternative(list)
	if err != nil {
		return err
	}
	return sender.sendMIME(ctx, list, *body)
}
