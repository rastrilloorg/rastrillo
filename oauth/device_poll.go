package oauth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// What the token endpoint tells a polling client.
const (
	msgBadDevice = "The device code is invalid, or it was issued to " +
		"another client."
	msgPending = "The person hasn't answered yet. Ask again after the " +
		"interval."
	msgSlowDown = "Polling too often. Wait at least the interval between " +
		"requests, and add 5 seconds to it."
	msgDeviceDenied  = "The person denied the request."
	msgDeviceExpired = "The request expired before the person approved it. " +
		"Start again."
	msgDeviceReused = "This device code's tokens were already given, so " +
		"its connection has ended. Start again."
)

// poll answers the token endpoint's device_code grant.
func (server *Server) poll(
	ctx context.Context, form url.Values,
) (tokenAnswer, *problem) {
	switch {
	case form.Get("device_code") == "":
		return tokenAnswer{}, missing("device_code")
	case form.Get("client_id") == "":
		return tokenAnswer{}, &problem{http.StatusUnauthorized,
			"invalid_client", msgNoClient}
	}
	now := server.cfg.Now()
	sum := sha256.Sum256([]byte(form.Get("device_code")))
	device, err := server.cfg.Store.PollDevice(ctx, sum[:],
		form.Get("client_id"), now)
	if errors.Is(err, ErrNotFound) {
		return tokenAnswer{}, refuse("invalid_grant", msgBadDevice)
	}
	if err != nil {
		return tokenAnswer{}, server.serverError("polling a device", err)
	}
	return server.pollAnswer(ctx, device, now)
}

// pollAnswer is what a poll is told, by the request's state as it was
// before this poll.
func (server *Server) pollAnswer(
	ctx context.Context, device Device, now time.Time,
) (tokenAnswer, *problem) {
	expired := !now.Before(device.Expires)
	switch device.Status {
	case DeviceDenied:
		return tokenAnswer{}, refuse("access_denied", msgDeviceDenied)
	case DeviceTaken:
		return tokenAnswer{}, server.reused(ctx, device.Connection,
			msgDeviceReused)
	case DeviceApproved:
		if expired {
			if err := server.end(ctx, device.Connection); err != nil {
				return tokenAnswer{}, server.serverError(
					"ending an expired device connection", err)
			}
			return tokenAnswer{}, refuse("expired_token", msgDeviceExpired)
		}
		return server.firstTokens(ctx, device.Connection)
	}
	switch {
	case expired:
		return tokenAnswer{}, refuse("expired_token", msgDeviceExpired)
	case !device.Polled.IsZero() &&
		now.Sub(device.Polled) < deviceInterval*time.Second-pollSlack:
		return tokenAnswer{}, refuse("slow_down", msgSlowDown)
	}
	return tokenAnswer{}, refuse("authorization_pending", msgPending)
}
