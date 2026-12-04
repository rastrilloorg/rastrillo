// Package push is the client for CARLOS platform push submission: the
// app holds no APNs key, and hands each notification to POST /v1/push on
// its own control socket. The platform's design is
// docs/superpowers/specs/2026-11-20-platform-push-submission-design.md
// in the CARLOS repository, §4 for the verb.
//
// Nothing here formats a device token or payload bytes into an error or
// a log line: both are the person's, and a log outlives the push.
package push

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

// CarlosPushEnv is set to "submit" by the CARLOS agent, and only by it,
// when the platform provides the push verb.
const CarlosPushEnv = "CARLOS_PUSH"

// Notification is one push to one device or Live Activity.
type Notification struct {
	// ID is sent as apns-id. It must be a canonical lowercase UUID, or
	// empty to let Apple make one.
	ID string
	// Token is the device or Live Activity token, in hex.
	Token string
	// Environment is "production" or "development".
	Environment string
	Topic       string
	// PushType is "alert", "background" or "liveactivity".
	PushType string
	// Priority is 5 or 10. Apple refuses a background push at 10.
	Priority   int
	CollapseID string
	// Expiration is apns-expiration. The zero time sends none.
	Expiration time.Time
	// Payload is a JSON object, at most 4096 bytes once compacted.
	Payload []byte
}

// Result is Apple's answer to a push the platform handed over. Any
// Status is an answer, not an error: read it with Delivered and Gone.
type Result struct {
	Status int
	APNsID string
	Reason string
	// Timestamp is when Apple last confirmed a 410 token was invalid;
	// zero when Apple sent none.
	Timestamp time.Time
}

// Delivered reports whether Apple accepted the push.
func (result Result) Delivered() bool { return result.Status == 200 }

// Gone reports whether the token will never work again and should be
// forgotten: a 410 (Unregistered, ExpiredToken), or a 400 that says the
// token is not this app's (BadDeviceToken, DeviceTokenNotForTopic).
func (result Result) Gone() bool {
	switch result.Status {
	case 410:
		return true
	case 400:
		return result.Reason == "BadDeviceToken" ||
			result.Reason == "DeviceTokenNotForTopic"
	}
	return false
}

// Sender sends a notification. A nil error means Apple answered, so
// look at the Result; an error means the platform refused (RefusalError)
// or nobody can say whether Apple was reached (ErrUnconfirmed, or a
// transport error).
//
// A Sender never retries an answer from Apple, a 500 or 503 included.
// Apple asks for 15 minutes before a retry of its 5xx; that wait, and
// whether to retry at all, is the caller's queue's decision.
type Sender interface {
	Send(ctx context.Context, note Notification) (Result, error)
}

// Logged is a Sender for development with no platform: it logs the
// notification's metadata and answers as though Apple delivered it. It
// logs no token and no payload, only the payload's size.
type Logged struct{ Logger *slog.Logger }

// Send logs note and answers 200 with note.ID as the APNs id.
func (logged Logged) Send(
	_ context.Context, note Notification,
) (Result, error) {
	logger := logged.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("rastrillo/push: would send",
		"id", note.ID, "topic", note.Topic, "push_type", note.PushType,
		"priority", note.Priority, "environment", note.Environment,
		"collapse_id", note.CollapseID, "payload_bytes", len(note.Payload))
	return Result{Status: 200, APNsID: note.ID}, nil
}

// liveActivitySuffix ends a Live Activity push's topic.
const liveActivitySuffix = ".push-type.liveactivity"

func isLiveActivityTopic(topic string) bool {
	return strings.HasSuffix(topic, liveActivitySuffix)
}
