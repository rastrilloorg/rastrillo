package mail

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// listTransport sends one list message from app@example.com through
// SendList and hands back the message as the relay or the platform
// received it.
type listTransport struct {
	name string
	send func(t *testing.T, list ListMessage) ([]byte, error)
}

// listTransports are the two senders SendList reaches the wire through.
var listTransports = []listTransport{
	{"smtp", func(t *testing.T, list ListMessage) ([]byte, error) {
		got, address := fakeRelay(t)
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		sender := SMTP(host, port, "app@example.com", "", "")
		if err := SendList(context.Background(), sender,
			list); err != nil {
			return nil, err
		}
		select {
		case wire := <-got:
			return undotted(dataOf(t, wire)), nil
		case <-time.After(5 * time.Second):
			t.Fatal("the relay never saw the message")
			return nil, nil
		}
	}},
	{"submit", func(t *testing.T, list ListMessage) ([]byte, error) {
		fake := newFakeControl(t)
		if err := SendList(context.Background(),
			fake.sender("app@example.com"), list); err != nil {
			return nil, err
		}
		if fake.requests() != 1 {
			t.Fatalf("requests = %d, want 1", fake.requests())
		}
		return fake.raws[0], nil
	}},
}

// undotted undoes SMTP's dot-stuffing (RFC 5321 4.5.2), so a line the
// message began with a dot reads as it was written.
func undotted(data []byte) []byte {
	lines := strings.Split(string(data), "\r\n")
	for index, line := range lines {
		lines[index] = strings.TrimPrefix(line, ".")
	}
	return []byte(strings.Join(lines, "\r\n"))
}
