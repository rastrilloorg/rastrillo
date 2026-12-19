package outbox

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/mail"
	"gorm.io/gorm"
)

// fakeSender answers every Send with err.
type fakeSender struct {
	err  error
	sent []Message
}

func (fake *fakeSender) Send(
	_ context.Context, to, subject, body string,
) error {
	fake.sent = append(fake.sent, Message{to, subject, body})
	return fake.err
}

func submit(code string) error {
	return fmt.Errorf("send: %w", &mail.SubmitError{Status: 400, Code: code})
}

// codeConstants lists the Code* names declared in mail/submit.go.
func codeConstants(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../mail/submit.go",
		nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	ast.Inspect(file, func(node ast.Node) bool {
		if spec, ok := node.(*ast.ValueSpec); ok {
			for _, name := range spec.Names {
				if strings.HasPrefix(name.Name, "Code") {
					names = append(names, name.Name)
				}
			}
		}
		return true
	})
	return names
}

func TestMailMapsEveryOutcome(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		state  string
		due    int64 // seconds after now, when queued
		paused time.Duration
	}{
		{"nil", nil, "sent", 0, 0},
		{"RATE", submit(mail.CodeRate), "queued", 60, 0},
		{"CAP_REACHED", submit(mail.CodeCapReached), "queued", 60,
			15 * time.Minute},
		{"PAUSED", submit(mail.CodePaused), "queued", 60, 15 * time.Minute},
		{"MAILER_UNAVAILABLE", submit(mail.CodeMailerUnavailable),
			"queued", 60, 15 * time.Minute},
		{"REJECTED", submit(mail.CodeRejected), "failed", 0, 0},
		{"FROM_NOT_ALLOWED", submit(mail.CodeFromNotAllowed), "failed",
			0, 0},
		{"BAD_REQUEST", submit(mail.CodeBadRequest), "failed", 0, 0},
		{"ROUTE_NOT_ON_BOX", submit(mail.CodeRouteNotOnBox), "queued",
			60, 0},
		{"SUBMISSION_OFF", submit(mail.CodeSubmissionOff), "queued", 60,
			0},
		{"no code", &mail.SubmitError{Status: 502}, "queued", 60, 0},
		{"ErrUnconfirmed", fmt.Errorf("x: %w", mail.ErrUnconfirmed),
			"held", 0, 0},
		{"ErrMaybeSent", fmt.Errorf("x: %w", mail.ErrMaybeSent), "held",
			0, 0},
		{"plain", errors.New("boom"), "queued", 60, 0},
	}
	for _, name := range codeConstants(t) {
		want := strings.ToUpper(strings.TrimPrefix(name, "Code"))
		found := false
		for _, test := range tests {
			if strings.ReplaceAll(test.name, "_", "") == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is not in the table", name)
		}
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			box, database, clk := newBox(t)
			fake := &fakeSender{err: test.err}
			queue := Mail(box, fake)
			if _, err := enqueueMail(t, box, queue, "m1"); err != nil {
				t.Fatal(err)
			}
			now := clk.Now()
			drain(t, box)
			row := rowOf(t, database, "m1")
			if row.State != test.state {
				t.Fatalf("state = %s, want %s (%s)", row.State, test.state,
					row.LastError)
			}
			if test.state == "queued" && row.Due != now.Unix()+test.due {
				// Plain errors take the first backoff step, a minute.
				t.Errorf("due_at = now+%d, want now+%d", row.Due-now.Unix(),
					test.due)
			}
			if got := box.paused["mail"]; test.paused > 0 &&
				!got.Equal(now.Add(test.paused)) {
				t.Errorf("paused until %v, want %v", got,
					now.Add(test.paused))
			} else if test.paused == 0 && got.After(now) {
				t.Errorf("kind paused until %v, want no pause", got)
			}
			if len(fake.sent) != 1 || fake.sent[0] !=
				(Message{"a@b.example", "hi", "body"}) {
				t.Errorf("sent = %+v", fake.sent)
			}
		})
	}
}

func enqueueMail(
	t *testing.T, box *Box, queue *Queue[Message], key string,
) (bool, error) {
	t.Helper()
	var created bool
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		var err error
		created, err = queue.Enqueue(tx, key,
			Message{"a@b.example", "hi", "body"})
		return err
	})
	return created, err
}
