package mail

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Message is one transactional email to one person, as text and,
// optionally, the same words laid out as HTML. There is no From, Cc or
// Bcc, as there is none on ListMessage: the envelope belongs to the
// Sender.
type Message struct {
	To      string
	Subject string

	// Text is the message, and is required with HTML. It is what a
	// client that shows text displays, what Logged logs, and all that
	// a Sender knowing only Send delivers.
	Text string

	// HTML is Text laid out, sent beside it as multipart/alternative.
	// Build it with Transactional, from the same words. Empty sends
	// Text alone, exactly as Send does.
	HTML string
}

// MessageSender additionally delivers a Message with its HTML part.
// Both senders this package returns implement it; Logged does not, so
// it logs the text alone.
type MessageSender interface {
	Sender
	SendMessage(ctx context.Context, message Message) error
}

// errNoText is the refusal of HTML without Text. HTML alone would reach
// a reader whose client shows text, and the log, as nothing at all.
var errNoText = errors.New("rastrillo/mail: the message has HTML but " +
	"no Text; set Text to the same words, which is what a text-only " +
	"client and the log show")

// SendMessage sends message through sender: as text and HTML when the
// sender is a MessageSender, and otherwise as the text alone through
// Send. Falling back is right here, as it is not for SendList: the text
// is the whole message, and the HTML only its layout, so a wrapper an
// app wrote before HTML mail still delivers it. A wrapper that should
// send HTML implements SendMessage and passes it through.
func SendMessage(ctx context.Context, sender Sender, message Message) error {
	if message.HTML != "" && message.Text == "" {
		return errNoText
	}
	if html, ok := sender.(MessageSender); ok && message.HTML != "" {
		return html.SendMessage(ctx, message)
	}
	return sender.Send(ctx, message.To, message.Subject, message.Text)
}

func (sender *smtpSender) SendMessage(
	ctx context.Context, message Message,
) error {
	body, err := alternative(message)
	switch {
	case err != nil:
		return err
	case body == nil:
		return sender.Send(ctx, message.To, message.Subject, message.Text)
	}
	return sender.sendMIME(ctx,
		ListMessage{To: message.To, Subject: message.Subject}, *body)
}

// sendMIME sends list's headers around body, as the submit path writes
// them, encoded and folded: a translated Subject is the ordinary case
// here, where Send's historical raw headers would put UTF-8 in a
// header. The envelope takes bare addresses, as the submit path's does:
// a display name the header can now carry has no place in MAIL FROM.
func (sender *smtpSender) sendMIME(
	ctx context.Context, list ListMessage, body part,
) error {
	from, err := envelopeFrom(sender.from)
	if err != nil {
		return err
	}
	recipient, err := envelopeRecipient(list.To)
	if err != nil {
		return err
	}
	raw, err := mimeMessage(sender.from, list, time.Now(), body)
	if err != nil {
		return err
	}
	if err := sender.deliver(ctx, from, recipient, raw); err != nil {
		return fmt.Errorf("rastrillo/mail: send to %s: %w", list.To, err)
	}
	return nil
}

func (sender *submitSender) SendMessage(
	ctx context.Context, message Message,
) error {
	body, err := alternative(message)
	switch {
	case err != nil:
		return err
	case body == nil:
		return sender.Send(ctx, message.To, message.Subject, message.Text)
	}
	return sender.send(ctx,
		ListMessage{To: message.To, Subject: message.Subject}, *body)
}

// alternative is message's text and HTML as one multipart/alternative
// part, text first: a client shows the last part it can render, so the
// HTML wins where it is read and the text stands everywhere else. It is
// nil for a message with no HTML, which is sent as text alone. Both
// parts are quoted-printable, which keeps every line within RFC 5322's
// limit whatever the HTML's line lengths, and the boundary holds "=_",
// which quoted-printable never writes, so no caller's words can end a
// part early.
func alternative(message Message) (*part, error) {
	if message.HTML == "" {
		return nil, nil
	}
	if message.Text == "" {
		return nil, errNoText
	}
	boundary := "=_" + rand.Text()
	var body strings.Builder
	for _, section := range []struct{ kind, content string }{
		{"text/plain", message.Text},
		{"text/html", message.HTML},
	} {
		body.WriteString("--" + boundary + "\r\n" +
			"Content-Type: " + section.kind + "; charset=utf-8\r\n" +
			"Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		body.Write(quotedPrintable([]byte(section.content)))
		body.WriteString("\r\n")
	}
	body.WriteString("--" + boundary + "--\r\n")
	return &part{
		header: "Content-Type: multipart/alternative; boundary=\"" +
			boundary + "\"\r\n",
		body: []byte(body.String()),
	}, nil
}
