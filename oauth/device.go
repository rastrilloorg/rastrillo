package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/clientip"
	"amadan.net/rastrillo/rastrillo/csrf"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// The device authorization grant (RFC 8628): an agent that is not the
// person's browser asks for a code, the person approves it in their own
// browser, and the agent polls for the tokens. Docs:
// docs/superpowers/specs/2026-12-04-oauth-device-flow-design.md.

// deviceGrant is the grant type a client polls with.
const deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

const (
	// deviceLife is how long a person has to answer.
	deviceLife = 10 * time.Minute
	// deviceInterval is the least time between polls, in seconds.
	deviceInterval = 5
	// userAlphabet is RFC 8628 §6.1's: no vowels, so no words, and
	// nothing that reads as another letter.
	userAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	userLength   = 8
	// codeTries is how many codes a person may enter in tryWindow,
	// right or wrong, before the page asks them to wait.
	codeTries = 10
	tryWindow = 10 * time.Minute
	// pollSlack is how early a poll may come and still not be told to
	// slow down: polls are stored to the second, and a client polling
	// at the interval meets network jitter.
	pollSlack = time.Second
)

// What the device page tells the person.
const (
	msgWrongCode = "That code isn't right, or it has expired. Check the " +
		"code your app shows and try again."
	msgTooManyCodes = "You've entered too many codes. Wait ten minutes, " +
		"then try again."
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

// devices is the device flow's own state on a Server.
type devices struct {
	// ask limits device authorization requests per client address.
	ask *limiter
	// tries counts the codes each person entered.
	tries *limiter
}

func newDevices() *devices {
	return &devices{
		ask:   &limiter{max: registerLimit, window: registerWindow},
		tries: &limiter{max: codeTries, window: tryWindow},
	}
}

type deviceAnswer struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// deviceAuthorization answers POST /oauth/device_authorization: a
// client asks for a device code and a user code.
func (server *Server) deviceAuthorization(
	response http.ResponseWriter, request *http.Request,
) {
	now := server.cfg.Now()
	address := clientip.From(request, server.cfg.Hops)
	if !server.devices.ask.allow(limitKey(address), now) {
		response.Header().Set("Retry-After",
			strconv.Itoa(int(registerWindow/time.Second)))
		oauthError(response, http.StatusTooManyRequests, "slow_down",
			"Too many device requests. Try again in one minute.")
		return
	}
	form, fail := readForm(response, request)
	if fail != nil {
		fail.write(response)
		return
	}
	device, fail := server.deviceRequest(request.Context(), form, now)
	if fail != nil {
		fail.write(response)
		return
	}
	answer, err := server.saveDevice(request.Context(), device, now)
	if err != nil {
		server.serverError("saving a device request", err).write(response)
		return
	}
	writeJSON(response, http.StatusOK, answer)
}

// deviceRequest checks the request's client, resource and scope.
func (server *Server) deviceRequest(
	ctx context.Context, form url.Values, now time.Time,
) (Device, *problem) {
	id := form.Get("client_id")
	if id == "" {
		return Device{}, &problem{http.StatusUnauthorized, "invalid_client",
			msgNoClient}
	}
	client, err := server.clients.resolve(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) || documentID(id) {
			return Device{}, &problem{http.StatusUnauthorized,
				"invalid_client", "client_id names no client this site " +
					"knows."}
		}
		return Device{}, server.serverError("resolving a client", err)
	}
	resource := form.Get("resource")
	if resource != server.issuer+doorMCP && resource != server.issuer+doorJSON {
		return Device{}, refuse("invalid_target", "resource must be "+
			server.issuer+doorMCP+" or "+server.issuer+doorJSON+".")
	}
	access, ok := parseScope(form.Get("scope"))
	if !ok {
		return Device{}, refuse("invalid_scope",
			"scope may contain only read and write.")
	}
	return Device{
		ClientID: client.ID, ClientName: client.Name, Resource: resource,
		Requested: access, Expires: now.Add(deviceLife),
		Status: DeviceWaiting,
	}, nil
}

// saveDevice gives device its codes and stores it. A user code another
// waiting request holds is drawn again.
func (server *Server) saveDevice(
	ctx context.Context, device Device, now time.Time,
) (deviceAnswer, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return deviceAnswer{}, err
	}
	code := base64.RawURLEncoding.EncodeToString(secret)
	hash := sha256.Sum256([]byte(code))
	device.Hash = hash[:]
	var err error
	for range 3 {
		var user string
		if user, err = newUserCode(); err != nil {
			return deviceAnswer{}, err
		}
		device.UserHash = userHash(user)
		if err = server.cfg.Store.SaveDevice(ctx, device, now); err == nil {
			shown := showUserCode(user)
			page := server.issuer + "/oauth/device"
			return deviceAnswer{
				DeviceCode: code, UserCode: shown, VerificationURI: page,
				VerificationURIComplete: page + "?user_code=" + shown,
				ExpiresIn:               int(deviceLife / time.Second),
				Interval:                deviceInterval,
			}, nil
		}
	}
	return deviceAnswer{}, err
}

// newUserCode draws eight letters from userAlphabet.
func newUserCode() (string, error) {
	code := make([]byte, userLength)
	for index := range code {
		pick, err := rand.Int(rand.Reader,
			big.NewInt(int64(len(userAlphabet))))
		if err != nil {
			return "", err
		}
		code[index] = userAlphabet[pick.Int64()]
	}
	return string(code), nil
}

// showUserCode is the code as people read it: two groups of four.
func showUserCode(code string) string { return code[:4] + "-" + code[4:] }

// readUserCode reads a typed code back: any case, with or without its
// hyphen and spaces. ok is false for anything that could not be one.
func readUserCode(typed string) (string, bool) {
	code := strings.Map(func(character rune) rune {
		if character == '-' || character == ' ' {
			return -1
		}
		return character
	}, strings.ToUpper(strings.TrimSpace(typed)))
	if len(code) != userLength {
		return "", false
	}
	for _, character := range code {
		if !strings.ContainsRune(userAlphabet, character) {
			return "", false
		}
	}
	return code, true
}

func userHash(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}

// devicePage answers GET /oauth/device: the field for the code, or,
// with user_code, the approve page for it. A user_code arriving from
// another site, or a sibling subdomain, only fills the field: looking
// it up would let any page spend the person's tries, ten links locking
// them out, and save approvals in their name.
func (server *Server) devicePage(
	response http.ResponseWriter, request *http.Request,
) {
	sess, ok := server.signedIn(response, request, request.URL.RequestURI())
	if !ok {
		return
	}
	typed, ok := one(request.URL.Query(), "user_code")
	if !ok || typed == "" || !direct(request) {
		page := server.devicePageOf("")
		page.UserCode = typed
		server.render(response, request, http.StatusOK, page)
		return
	}
	server.approveDevice(response, request, sess, typed)
}

// direct is whether a request came from this origin's own page or from
// the person (an address typed or opened from another app), not from
// another site. A browser without Fetch Metadata counts as direct.
func direct(request *http.Request) bool {
	switch request.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	}
	return false
}

// deviceEnter answers POST /oauth/device: the code the person typed.
func (server *Server) deviceEnter(
	response http.ResponseWriter, request *http.Request,
) {
	if !csrf.SameOrigin(request, server.cfg.Origin) {
		server.errorPage(response, request, http.StatusForbidden, msgCrossSite)
		return
	}
	request.Body = http.MaxBytesReader(response, request.Body, maxAnswer)
	if err := request.ParseForm(); err != nil {
		server.errorPage(response, request, http.StatusBadRequest, msgBadForm)
		return
	}
	sess, ok := server.signedIn(response, request,
		server.cfg.Base+"/oauth/device")
	if !ok {
		return
	}
	server.approveDevice(response, request, sess,
		request.PostForm.Get("user_code"))
}

func (server *Server) devicePageOf(problem string) Page {
	return Page{Kind: "device", SiteName: server.cfg.SiteName, Error: problem}
}

// approveDevice finds the waiting request a typed code names and shows
// the approve page for it, with an approval saved as authorize saves
// one. Every code entered counts against the person, before it is
// looked up, so concurrent guesses can't outrun the count; past the
// limit no code is looked up at all.
func (server *Server) approveDevice(
	response http.ResponseWriter, request *http.Request,
	sess sessions.Session, typed string,
) {
	ctx, now := request.Context(), server.cfg.Now()
	if !server.devices.tries.allow(sess.Subject, now) {
		server.render(response, request, http.StatusTooManyRequests,
			server.devicePageOf(msgTooManyCodes))
		return
	}
	code, ok := readUserCode(typed)
	var device Device
	err := ErrNotFound
	if ok {
		device, err = server.cfg.Store.DeviceByUser(ctx, userHash(code), now)
	}
	if errors.Is(err, ErrNotFound) {
		server.render(response, request, http.StatusBadRequest,
			server.devicePageOf(msgWrongCode))
		return
	}
	if err != nil {
		server.failed(response, request, "finding a device request", err)
		return
	}
	shown := showUserCode(code)
	pending := Pending{
		Subject: sess.Subject, ClientID: device.ClientID,
		ClientName: device.ClientName, Resource: device.Resource,
		Return:    server.cfg.Base + "/oauth/device?user_code=" + shown,
		Requested: device.Requested, Device: hex.EncodeToString(device.Hash),
		Expires: now.Add(pendingLife),
	}
	if device.Expires.Before(pending.Expires) {
		pending.Expires = device.Expires
	}
	if pending.ID, err = newID(); err == nil {
		err = server.cfg.Store.SavePending(ctx, pending)
	}
	if err != nil {
		server.failed(response, request, "saving a pending approval", err)
		return
	}
	page := Page{
		Kind: "approve", SiteName: server.cfg.SiteName,
		ClientName: device.ClientName, Requested: device.Requested,
		Pending: pending.ID, Device: true, UserCode: shown,
		SelfNamed: !documentID(device.ClientID),
	}
	if !page.SelfNamed {
		page.ClientDomain = hostOf(device.ClientID)
	}
	server.render(response, request, http.StatusOK, page)
}

// decideDevice carries out the person's answer to an approval for a
// device request: it makes the connection, or denies the request, and
// says so. Nothing redirects: the agent learns the answer by polling.
func (server *Server) decideDevice(
	response http.ResponseWriter, request *http.Request, pending Pending,
	form answerForm, now time.Time,
) {
	ctx := request.Context()
	var connection *Connection
	if form.approve {
		id, err := newID()
		if err != nil {
			server.failed(response, request, "making a connection id", err)
			return
		}
		connection = &Connection{
			ID: id, Subject: pending.Subject, ClientID: pending.ClientID,
			ClientName: pending.ClientName, Resource: pending.Resource,
			Access:  min(pending.Requested, form.access),
			Created: now, LastUsed: now,
		}
	}
	_, err := server.cfg.Store.AnswerDevice(ctx, pending.ID,
		pending.Subject, connection, now)
	if err != nil {
		server.notPending(response, request, err)
		return
	}
	if connection == nil {
		server.errorPage(response, request, http.StatusOK, msgDenied)
		return
	}
	server.render(response, request, http.StatusOK, Page{
		Kind: "approved", SiteName: server.cfg.SiteName,
		ClientName: pending.ClientName, Requested: connection.Access,
	})
}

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
