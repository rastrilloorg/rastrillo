package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	controlSocketEnv = "CARLOS_CONTROL_SOCKET"
	adminTokenEnv    = "CARLOS_ADMIN_TOKEN"
	submitURL        = "http://carlos/v1/push"
	// maxAnswer bounds what is read of the platform's answer.
	maxAnswer = 4096
	// maxPayload is Apple's limit, checked on the compacted payload.
	maxPayload = 4096
	// maxTokenHex is the longest device token the verb takes, in hex
	// characters.
	maxTokenHex = 1024
	maxCollapse = 64
	// defaultTimeout bounds a send whose context has no deadline.
	defaultTimeout = 30 * time.Second
	// maxRetries is how many times a platform 503 is tried again.
	maxRetries = 2
	// defaultRetryAfter is the wait for a 503 that names none.
	defaultRetryAfter = time.Second
)

// ErrUnconfirmed is a 200 from the platform that does not carry Apple's
// status. The push may have gone, so nothing retries it.
var ErrUnconfirmed = errors.New("rastrillo/push: the platform answered " +
	"200 without Apple's status, so the push may or may not have been " +
	"sent; do not assume either")

// The codes the verb answers with, in RefusalError.Code.
const (
	CodeBadRequest          = "BAD_REQUEST"
	CodePayloadTooLarge     = "PAYLOAD_TOO_LARGE"
	CodeTopicNotAllowed     = "TOPIC_NOT_ALLOWED"
	CodeEnvironmentNotArmed = "ENVIRONMENT_NOT_ARMED"
	CodePaused              = "PAUSED"
	CodeRate                = "RATE"
	CodePusherUnavailable   = "PUSHER_UNAVAILABLE"
	CodeAPNsUnavailable     = "APNS_UNAVAILABLE"
)

// submitSlots holds this process to four requests in flight, the
// verb's limit per control socket.
var submitSlots = make(chan struct{}, 4)

// pushWait sleeps for wait or until ctx ends. A variable so tests need not
// sleep.
var pushWait = func(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// RefusalError is the platform refusing the push, as opposed to Apple
// answering it. RetryAfter is the platform's Retry-After, zero when it
// sent none. A 401 carries no code.
type RefusalError struct {
	Status     int
	Code       string
	RetryAfter time.Duration
}

func (refusal *RefusalError) Error() string {
	code := refusal.Code
	if code == "" {
		code = http.StatusText(refusal.Status)
	}
	text := fmt.Sprintf("rastrillo/push: the platform refused the push: "+
		"%d %s", refusal.Status, code)
	if refusal.RetryAfter > 0 {
		text += fmt.Sprintf(" (retry after %s)", refusal.RetryAfter)
	}
	return text
}

// Temporary reports whether the same push may succeed later: a 429
// (after RetryAfter) or a 503.
func (refusal *RefusalError) Temporary() bool {
	return refusal.Status == http.StatusTooManyRequests ||
		refusal.Status == http.StatusServiceUnavailable
}

// FromCarlos returns the Sender for an app on CARLOS: Submit, when
// $CARLOS_PUSH is "submit". Otherwise it returns (nil, nil) and the
// caller chooses its own transport. Under "submit" a missing
// $CARLOS_CONTROL_SOCKET or $CARLOS_ADMIN_TOKEN is an error, so the app
// finds out at start, not at the first push.
func FromCarlos(getenv func(string) string) (Sender, error) {
	if getenv(CarlosPushEnv) != "submit" {
		return nil, nil
	}
	socket := getenv(controlSocketEnv)
	if socket == "" {
		return nil, fmt.Errorf("rastrillo/push: %s=submit but $%s is not "+
			"set; only the CARLOS agent should set %s", CarlosPushEnv,
			controlSocketEnv, CarlosPushEnv)
	}
	if getenv(adminTokenEnv) == "" {
		return nil, fmt.Errorf("rastrillo/push: %s=submit but $%s is not "+
			"set; restart the instance so the agent mints one",
			CarlosPushEnv, adminTokenEnv)
	}
	return Submit(socket, ""), nil
}

// Submit returns a Sender that hands each notification to the
// platform's push verb over the control socket at socket. An empty
// token is read from $CARLOS_ADMIN_TOKEN on every send.
//
// A platform 503 is retried at most twice, each time after its
// Retry-After (one second when it names none) and only if that wait
// fits before the context's deadline; without a deadline the send gets
// 30 seconds. A 429 is never retried, and neither is any answer from
// Apple: see Sender. NoRetry turns the 503 retries off, for an app whose
// own queue retries.
func Submit(socket, token string, options ...Option) Sender {
	sender := &submitSender{socket: socket, token: token, retries: maxRetries}
	for _, option := range options {
		option(sender)
	}
	return sender
}

// Option changes how Submit sends.
type Option func(*submitSender)

// NoRetry makes a platform 503 final: the RefusalError, with its
// RetryAfter, goes straight back to the caller, whose queue decides.
func NoRetry() Option {
	return func(sender *submitSender) { sender.retries = 0 }
}

type submitSender struct {
	socket, token string
	retries       int
}

func (sender *submitSender) Send(
	ctx context.Context, note Notification,
) (Result, error) {
	body, err := note.body()
	if err != nil {
		return Result{}, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	for attempt := 0; ; attempt++ {
		result, err := sender.post(ctx, body)
		var refusal *RefusalError
		if !errors.As(err, &refusal) ||
			refusal.Status != http.StatusServiceUnavailable ||
			attempt >= sender.retries {
			return result, err
		}
		wait := refusal.RetryAfter
		if wait <= 0 {
			wait = defaultRetryAfter
		}
		if deadline, _ := ctx.Deadline(); time.Until(deadline) <= wait {
			return result, err
		}
		if pushWait(ctx, wait) != nil {
			return result, err
		}
	}
}

// post is one request. The URL's host is a placeholder: the transport
// dials the socket.
func (sender *submitSender) post(
	ctx context.Context, body []byte,
) (Result, error) {
	select {
	case submitSlots <- struct{}{}:
		defer func() { <-submitSlots }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		submitURL, bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Authorization", "Bearer "+sender.bearer())
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", sender.socket)
		},
	}}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("rastrillo/push: POST /v1/push on %s: %w",
			sender.socket, err)
	}
	defer response.Body.Close()
	return answer(response)
}

func (sender *submitSender) bearer() string {
	if sender.token != "" {
		return sender.token
	}
	return os.Getenv(adminTokenEnv)
}

// answer is the Result for a 200 that carries Apple's status,
// ErrUnconfirmed for any other 200, and a RefusalError for anything
// else. A 401 has a plain-text body, so its Code is empty.
func answer(response *http.Response) (Result, error) {
	var apple struct {
		Status    *int   `json:"status"`
		APNsID    string `json:"apns_id"`
		Reason    string `json:"reason"`
		Timestamp int64  `json:"timestamp"`
		Code      string `json:"code"`
	}
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	decodeErr := json.Unmarshal(raw, &apple)
	if response.StatusCode == http.StatusOK {
		if readErr != nil || len(raw) > maxAnswer || decodeErr != nil ||
			apple.Status == nil {
			return Result{}, ErrUnconfirmed
		}
		result := Result{Status: *apple.Status, APNsID: apple.APNsID,
			Reason: apple.Reason}
		if apple.Timestamp > 0 {
			result.Timestamp = time.UnixMilli(apple.Timestamp)
		}
		return result, nil
	}
	return Result{}, &RefusalError{
		Status:     response.StatusCode,
		Code:       apple.Code,
		RetryAfter: retryAfter(response.Header.Get("Retry-After")),
	}
}

// maxRetryAfter is the longest Retry-After held, in seconds: the
// largest a time.Duration carries.
const maxRetryAfter = math.MaxInt64 / int64(time.Second)

// retryAfter reads Retry-After as seconds or an HTTP date, and is zero
// when it is neither. Seconds past what a Duration holds saturate.
func retryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	seconds, err := strconv.ParseInt(value, 10, 64)
	switch {
	case err == nil:
		return time.Duration(min(max(seconds, 0), maxRetryAfter)) *
			time.Second
	case errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(value, "-"):
		return time.Duration(maxRetryAfter) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		return max(time.Until(when), 0)
	}
	return 0
}
