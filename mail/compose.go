package mail

import (
	"fmt"
	"strings"
	"time"
)

// part is a message's content: its Content-Type and any other content
// headers, each ending CRLF, and the bytes that follow the blank line.
type part struct {
	header string
	body   []byte
}

// compose builds an RFC 5322 email around body. Every header value
// passes through the injection check: a bare CR or LF in a header value
// is header injection's entire attack surface (it starts a new header
// line, or the blank line that starts the body). The three source
// implementations silently stripped the bytes; refusing loudly is
// stricter and surfaces the caller bug instead of mailing a mangled
// header.
func compose(
	from string, list ListMessage, now time.Time, body part,
) ([]byte, error) {
	var out strings.Builder
	write := func(name, value string) error {
		if strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("rastrillo/mail: %s value %q contains "+
				"a line break", name, value)
		}
		fmt.Fprintf(&out, "%s: %s\r\n", name, value)
		return nil
	}
	if err := envelopeHeaders(write, from, list, now); err != nil {
		return nil, err
	}
	if err := listHeaders(write, list); err != nil {
		return nil, err
	}
	out.WriteString("MIME-Version: 1.0\r\n")
	out.WriteString(body.header)
	out.WriteString("\r\n")
	out.Write(body.body)
	return []byte(out.String()), nil
}

// headerWrite writes one checked header line.
type headerWrite func(name, value string) error

// envelopeHeaders writes the headers every message has, and the two
// identifying ones a caller may add.
func envelopeHeaders(
	write headerWrite, from string, list ListMessage, now time.Time,
) error {
	for _, header := range []struct{ name, value string }{
		{"From", from},
		{"To", list.To},
		{"Subject", list.Subject},
	} {
		if err := write(header.name, header.value); err != nil {
			return err
		}
	}
	// RFC 5322 requires a Date, and a message without one reads to a
	// spam filter as machine-generated bulk. Every relay would add its
	// own; ours is the honest one, and the only one under our control.
	if err := write("Date", now.Format(time.RFC1123Z)); err != nil {
		return err
	}
	if list.MessageID != "" {
		id, err := messageID(list.MessageID)
		if err != nil {
			return err
		}
		if err := write("Message-Id", "<"+id+">"); err != nil {
			return err
		}
	}
	if list.ReplyTo != "" {
		return write("Reply-To", list.ReplyTo)
	}
	return nil
}

// listHeaders writes a list's List-Id and its unsubscribe pair.
func listHeaders(write headerWrite, list ListMessage) error {
	if list.ListID != "" {
		id, err := listID(list.ListID)
		if err != nil {
			return err
		}
		if err := write("List-Id", "<"+id+">"); err != nil {
			return err
		}
	}
	if list.Unsubscribe == "" {
		return nil
	}
	address, err := unsubscribeURL(list.Unsubscribe)
	if err != nil {
		return err
	}
	if err := write("List-Unsubscribe", "<"+address+">"); err != nil {
		return err
	}
	// The pair is the point: List-Unsubscribe alone is a link a
	// provider may or may not surface, and the Post header is what
	// makes it the one-click button (RFC 8058). Emitting one without
	// the other is the misconfiguration this package exists to make
	// impossible, so they are written together.
	return write("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
}
