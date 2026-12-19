package mail

import (
	"context"
	"errors"
	"fmt"
)

// ListHTMLSender is a ListSender that says whether it delivers a
// ListMessage's HTML. Both senders this package returns say yes. A
// wrapper written before HTML existed may build a new ListMessage from
// the old fields and drop HTML without an error, so SendList hands HTML
// only to a sender that says it passes it on.
type ListHTMLSender interface {
	ListSender
	SendsListHTML() bool
}

// SendsListHTML reports whether sender delivers ListMessage.HTML. A
// sender that does not implement ListHTMLSender is assumed not to,
// unlike IsConfigured's guess: guessing wrong here sends a newsletter
// without its layout and reports it sent. A wrapper forwards it as
// SendsListHTML(inner), after passing HTML through in SendList.
func SendsListHTML(sender Sender) bool {
	html, ok := sender.(ListHTMLSender)
	return ok && html.SendsListHTML()
}

// listHTMLRefusal is SendList's answer to list HTML that sender may not
// deliver as it was built, or nil.
func listHTMLRefusal(sender Sender, list ListMessage) error {
	switch {
	case list.Body == "":
		return errNoBody
	case !IsConfigured(sender):
		return errListHTMLLogged
	case !SendsListHTML(sender):
		return fmt.Errorf("rastrillo/mail: %T does not say it sends "+
			"ListMessage.HTML, so it could drop the HTML; pass HTML "+
			"through in its SendList and implement SendsListHTML, or "+
			"send without HTML", sender)
	}
	return nil
}

func (sender *smtpSender) SendsListHTML() bool { return true }

func (sender *submitSender) SendsListHTML() bool { return true }

// errNoBody is the refusal of list HTML without Body, for errNoText's
// reason: HTML alone reaches a reader whose client shows text as
// nothing at all.
var errNoBody = errors.New("rastrillo/mail: the list message has HTML " +
	"but no Body; set Body to the same words, which is what a text-only " +
	"client shows")

// errListHTMLLogged is Logged's answer to list HTML. Logging the text and
// returning nil would report a newsletter as sent that went nowhere, and
// one that was not even what the caller built.
var errListHTMLLogged = errors.New("rastrillo/mail: no relay is " +
	"configured, so list mail with HTML is refused rather than logged; " +
	"configure a relay, and check IsConfigured before a mailing run")

// listAlternative is list's Body and HTML as one multipart/alternative
// part, built as a transactional message's is.
func listAlternative(list ListMessage) (*part, error) {
	if list.Body == "" {
		return nil, errNoBody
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
