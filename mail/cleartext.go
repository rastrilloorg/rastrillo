package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/smtp"
	"os"
)

// errCleartext is secure's refusal, worded for the operator who reads
// it in the log beside the address the message was for.
var errCleartext = errors.New("the relay offers no STARTTLS, so the " +
	"message would cross the network unencrypted; give the relay TLS, " +
	"or set <prefix>_SMTP_PLAINTEXT=1 if you trust the network between " +
	"the app and relay")

// secure starts TLS where the relay offers it. Where it does not, the
// message goes in the clear only to this machine or where the operator
// said the network is theirs: anyone else on the path could read it, a
// sign-in link say, and could strip the offer from a relay that made it.
func (sender *smtpSender) secure(client *smtp.Client) error {
	if offered, _ := client.Extension("STARTTLS"); offered {
		return client.StartTLS(&tls.Config{ServerName: sender.host})
	}
	if sender.plaintext || loopbackHost(sender.host) {
		return nil
	}
	return errCleartext
}

// loopbackHost is whether host names this machine.
func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

// trustingFromEnv lets sender, FromEnv's SMTP, send in the clear when
// <prefix>_SMTP_PLAINTEXT is 1: a relay on a network the operator
// trusts, a sidecar say, that has no certificate to offer.
func trustingFromEnv(prefix string, sender Sender) Sender {
	if os.Getenv(prefix+"_SMTP_PLAINTEXT") == "1" {
		sender.(*smtpSender).plaintext = true
	}
	return sender
}

// dialFunc dials as net.Dialer.DialContext does.
type dialFunc func(context.Context, string, string) (net.Conn, error)

// dialContext dials the relay at address: through net, unless a test
// has pointed dial at a relay of its own.
func (sender *smtpSender) dialContext(
	ctx context.Context, address string,
) (net.Conn, error) {
	if sender.dial != nil {
		return sender.dial(ctx, "tcp", address)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", address)
}
