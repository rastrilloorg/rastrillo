package outbox

import (
	"context"
	"errors"
	"time"

	"amadan.net/rastrillo/rastrillo/mail"
)

// Message is the payload of the mail kind.
type Message struct {
	To, Subject, Body string
}

// Mail registers the kind "mail" on box, which sends each Message
// through sender, and returns its queue. The transports' errors become
// outcomes: a rate limit retries after a minute, a cap, pause or
// unavailable mailer pauses the kind for 15 minutes, a refusal that no
// retry can fix fails the item, and a send that may have gone out is
// Uncertain, so it is held by default. Any other error is retried with
// the default backoff. A sender that only logs still sends, so
// development works.
func Mail(box *Box, sender mail.Sender) *Queue[Message] {
	return Register(box, Kind[Message]{
		Name: "mail",
		Send: func(ctx context.Context, item Item[Message]) error {
			msg := item.Payload
			err := sender.Send(ctx, msg.To, msg.Subject, msg.Body)
			return mailOutcome(err)
		},
	})
}

// mailOutcome maps a transport error to the outcome the drain
// understands. The sentinels come first: a send that may have been
// delivered must never be retried as if it had not.
func mailOutcome(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, mail.ErrUnconfirmed) ||
		errors.Is(err, mail.ErrMaybeSent) {
		return Uncertain(err)
	}
	var refusal *mail.SubmitError
	if !errors.As(err, &refusal) {
		return err
	}
	switch refusal.Code {
	case mail.CodeRate:
		return RetryAfter(time.Minute, err)
	case mail.CodeCapReached, mail.CodePaused, mail.CodeMailerUnavailable:
		return Pause(15*time.Minute, err)
	case mail.CodeRejected, mail.CodeFromNotAllowed, mail.CodeBadRequest:
		return Permanent(err)
	}
	return err
}
