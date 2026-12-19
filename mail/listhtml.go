package mail

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"
)

// ListHTMLSender is a ListSender that delivers ListMessage.HTML. A
// wrapper written before HTML existed may rebuild the message from the
// old fields and drop HTML without an error, so SendList hands HTML only
// to a sender that says it passes it on.
type ListHTMLSender interface {
	ListSender
	SendsListHTML() bool
}

// SendsListHTML reports whether sender delivers ListMessage.HTML. An
// unknown sender is assumed not to, unlike IsConfigured's guess, because
// guessing wrong here sends a newsletter without its layout and reports
// it sent.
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

// errNoBody is the refusal of list HTML without Body, for errNoText's
// reason: HTML alone reaches a reader whose client shows text as
// nothing at all.
var errNoBody = errors.New("rastrillo/mail: list message has HTML but " +
	"no Body; set Body to the plain-text version of the message")

// errListHTMLLogged is Logged's answer to list HTML. Logging the text and
// returning nil would report a newsletter as sent that went nowhere, and
// one that was not even what the caller built.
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

// sendListHTML sends list as text and HTML with its list headers. The
// headers are encoded and folded as SendMessage's are, so a plain list
// message keeps its historical raw headers and only HTML changes them.
func (sender *smtpSender) sendListHTML(
	ctx context.Context, list ListMessage,
) error {
	body, err := listAlternative(list)
	if err != nil {
		return err
	}
	return sender.sendMIME(ctx, list, *body)
}
