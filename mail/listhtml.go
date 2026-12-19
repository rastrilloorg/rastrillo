package mail

import (
	"context"
	"errors"
)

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
