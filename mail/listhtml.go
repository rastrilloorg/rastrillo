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

// SendsListHTML requires explicit support so a wrapper can safely
// forward its inner sender's answer. Check IsConfigured separately
// before starting a mailing.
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
		return errListHTMLLogged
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

// Returning nil from Logged would mark a newsletter as delivered.
var errListHTMLLogged = errors.New("rastrillo/mail: Logged cannot send " +
	"list mail with HTML; configure a relay before sending")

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
