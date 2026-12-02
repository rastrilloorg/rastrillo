package carlos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// ErrNoNextDuePush means the platform answered 404: its agent predates
// the next-due push. It is permanent for the life of the process, so a
// caller that pushes on every change should stop and rely on the
// platform's own probe.
var ErrNoNextDuePush = errors.New(
	"rastrillo/carlos: the platform has no next-due push")

// PushNextDue tells the platform when this instance next has work, so a
// hibernating instance is woken for it. The zero time means nothing is
// due. A push replaces the previous one; it is the instance's whole
// answer as of now, not a part to be merged.
//
//	err := carlos.PushNextDue(ctx, box.NextDue())
//
// The time is sent as Unix seconds. A time more than [MaxAhead] ahead, or
// before 1970, is refused here without a round trip. A ctx with no
// deadline gets a ten-second one.
//
// The errors worth branching on are [ErrNotOnCarlos], [ErrUnauthorized],
// [ErrNoNextDuePush] and [StatusError] for any other HTTP status. A
// refused time or a failed connection returns a plain error.
func PushNextDue(ctx context.Context, next time.Time) error {
	socket, token, err := control()
	if err != nil {
		return err
	}
	body, err := nextDueBody(next)
	if err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(
		ctx, http.MethodPut, "http://carlos/next-due", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("rastrillo/carlos: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return sendNextDue(req, socket)
}

// nextDueBody checks the bounds the platform enforces, so the caller
// gets a typed error without a round trip, and encodes the request.
func nextDueBody(next time.Time) ([]byte, error) {
	var due int64
	if !next.IsZero() {
		due = next.Unix()
		if due < 0 {
			return nil, fmt.Errorf(
				"rastrillo/carlos: next due: %v is before 1970", next)
		}
		if next.After(time.Now().Add(MaxAhead)) {
			return nil, fmt.Errorf(
				"rastrillo/carlos: next due: more than %d days ahead",
				int(MaxAhead.Hours()/24))
		}
	}
	return json.Marshal(struct {
		Due int64 `json:"due"`
	}{due})
}

// sendNextDue dials the control socket once and maps the status onto
// this package's errors. It is separate from do because do's path and
// its 409 and 429 mappings belong to the schedule verbs.
func sendNextDue(req *http.Request, socket string) error {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", socket)
	}
	// A redirect would be followed as a GET (302) and could end in a 204
	// for a request that never delivered the update; a 3xx is an error.
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{DialContext: dial},
	}
	defer client.CloseIdleConnections()

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("rastrillo/carlos: PUT %s: %w", socket, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return ErrNoNextDuePush
	}
	return &StatusError{
		Status: resp.StatusCode, Name: "next-due", Body: reason(resp.Body)}
}
