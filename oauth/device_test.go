package oauth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/oauth"
)

const deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

var userCodeShape = regexp.MustCompile(
	`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`)

type deviceStart struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

func withDevices(config *oauth.Config) { config.Devices = true }

func newDeviceFlow(t *testing.T) *tokenFlow {
	t.Helper()
	return newTokenFlow(t, withDevices)
}

func deviceForm(scope string) url.Values {
	return url.Values{
		"client_id": {"reg"}, "resource": {mcpResource}, "scope": {scope},
	}
}

// start asks for a device code as the agent would.
func (tf *tokenFlow) start(scope string) deviceStart {
	tf.t.Helper()
	recorder := tf.post("/oauth/device_authorization", deviceForm(scope))
	uncached(tf.t, recorder)
	if recorder.Code != http.StatusOK {
		tf.t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	var answer deviceStart
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		tf.t.Fatal(err)
	}
	return answer
}

func (tf *tokenFlow) poll(start deviceStart) *httptest.ResponseRecorder {
	return tf.token(url.Values{
		"grant_type": {deviceGrant}, "device_code": {start.DeviceCode},
		"client_id": {"reg"},
	})
}

// enter posts a typed code to the device page, from the same origin.
func (tf *tokenFlow) enter(typed string) *httptest.ResponseRecorder {
	tf.page = nil
	request := httptest.NewRequest(http.MethodPost, "/oauth/device",
		strings.NewReader(url.Values{"user_code": {typed}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	recorder := httptest.NewRecorder()
	tf.mux.ServeHTTP(recorder, request)
	return recorder
}

// open follows the verification address the agent showed, which fills
// the field, and sends it.
func (tf *tokenFlow) open(start deviceStart) oauth.Page {
	tf.t.Helper()
	tf.page = nil
	recorder := tf.get(strings.TrimPrefix(start.VerificationURIComplete,
		"https://a.test"))
	if recorder.Code != http.StatusOK || tf.page == nil ||
		tf.page.Kind != "device" || tf.page.UserCode != start.UserCode {
		tf.t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	recorder = tf.enter(tf.page.UserCode)
	if recorder.Code != http.StatusOK || tf.page == nil ||
		tf.page.Kind != "approve" {
		tf.t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	return *tf.page
}

// approveDevice opens the code and answers the approve page.
func (tf *tokenFlow) approveDevice(start deviceStart, access string) {
	tf.t.Helper()
	page := tf.open(start)
	recorder := tf.answer(page.Pending, "approve", access)
	if recorder.Code != http.StatusOK || tf.page == nil ||
		tf.page.Kind != "approved" || recorder.Header().Get("Location") != "" {
		tf.t.Fatalf("status %d, page %+v, Location %q", recorder.Code,
			tf.page, recorder.Header().Get("Location"))
	}
}

func TestDeviceFlow(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("read write")
	if !userCodeShape.MatchString(start.UserCode) {
		t.Errorf("user_code = %q", start.UserCode)
	}
	if start.VerificationURI != "https://a.test/oauth/device" ||
		start.VerificationURIComplete != start.VerificationURI+
			"?user_code="+start.UserCode ||
		start.ExpiresIn != 600 || start.Interval != 5 ||
		len(start.DeviceCode) < 40 {
		t.Errorf("answer %+v", start)
	}

	tf.refusedWith(tf.poll(start), http.StatusBadRequest,
		"authorization_pending")
	tf.refusedWith(tf.poll(start), http.StatusBadRequest, "slow_down")
	tf.now = tf.now.Add(5 * time.Second)
	tf.refusedWith(tf.poll(start), http.StatusBadRequest,
		"authorization_pending")

	// The bare page asks for the code.
	tf.page = nil
	if recorder := tf.get("/oauth/device"); recorder.Code != http.StatusOK ||
		tf.page == nil || tf.page.Kind != "device" || tf.page.Error != "" {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	// A code typed in lower case, with no hyphen, finds the request.
	typed := strings.ToLower(strings.ReplaceAll(start.UserCode, "-", " "))
	if recorder := tf.enter(typed); recorder.Code != http.StatusOK ||
		tf.page.Kind != "approve" {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	page := *tf.page
	if !page.Device || page.UserCode != start.UserCode ||
		page.ClientName != "Agent" || page.Requested != rastrillo.Write ||
		page.Pending == "" {
		t.Errorf("approve page %+v", page)
	}
	recorder := tf.answer(page.Pending, "approve", "read")
	if recorder.Code != http.StatusOK || tf.page.Kind != "approved" ||
		tf.page.Requested != rastrillo.Read {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	connections := tf.connections()
	if len(connections) != 1 || connections[0].Access != rastrillo.Read ||
		connections[0].ReturnHost != "" ||
		connections[0].Resource != mcpResource {
		t.Fatalf("connections %+v", connections)
	}

	tf.now = tf.now.Add(5 * time.Second)
	tokens := tf.issued(tf.poll(start))
	if tokens.Scope != "read" || tokens.RefreshToken == "" {
		t.Errorf("tokens %+v", tokens)
	}
	tf.works(tokens.AccessToken)
	refreshed := tf.issued(tf.token(refreshForm(tokens.RefreshToken)))
	tf.works(refreshed.AccessToken)

	// A device code is good for one set of tokens: asked again, it
	// ends the connection, as a reused code does.
	tf.refusedWith(tf.poll(start), http.StatusBadRequest, "invalid_grant")
	tf.ended()
	tf.dead(refreshed.AccessToken)
}

func TestDeviceDenied(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	page := tf.open(start)
	tf.errorPage(tf.answer(page.Pending, "deny", "write"), http.StatusOK)
	tf.ended()
	tf.refusedWith(tf.poll(start), http.StatusBadRequest, "access_denied")
	// Once answered, the code names nothing waiting.
	if recorder := tf.enter(start.UserCode); recorder.Code !=
		http.StatusBadRequest || tf.page.Kind != "device" ||
		tf.page.Error == "" {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
}

func TestDeviceAnsweredOnce(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	second := tf.open(start)
	tf.approveDevice(start, "write")
	// A second approval saved for the same request finds it answered.
	recorder := tf.answer(second.Pending, "approve", "write")
	if recorder.Code == http.StatusOK && tf.page.Kind == "approved" {
		t.Fatal("a request was approved twice")
	}
	if got := tf.connections(); len(got) != 1 {
		t.Fatalf("connections %+v", got)
	}
}

func TestDeviceExpires(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	tf.now = tf.now.Add(10 * time.Minute)
	tf.signInAs("ana")
	tf.refusedWith(tf.poll(start), http.StatusBadRequest, "expired_token")
	if recorder := tf.enter(start.UserCode); recorder.Code !=
		http.StatusBadRequest || tf.page.Kind != "device" {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}

	// Approved but never collected in time: the connection ends.
	late := tf.start("write")
	tf.approveDevice(late, "write")
	tf.now = tf.now.Add(10 * time.Minute)
	tf.refusedWith(tf.poll(late), http.StatusBadRequest, "expired_token")
	tf.ended()
}

func TestDeviceWrongClient(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	tf.refusedWith(tf.token(url.Values{
		"grant_type": {deviceGrant}, "device_code": {start.DeviceCode},
		"client_id": {"other"},
	}), http.StatusBadRequest, "invalid_grant")
	tf.refusedWith(tf.token(url.Values{
		"grant_type": {deviceGrant}, "device_code": {"nothing"},
		"client_id": {"reg"},
	}), http.StatusBadRequest, "invalid_grant")
	tf.refusedWith(tf.token(url.Values{
		"grant_type": {deviceGrant}, "client_id": {"reg"},
	}), http.StatusBadRequest, "invalid_request")
	// The wrong client's poll did not count as the right one's.
	tf.refusedWith(tf.poll(start), http.StatusBadRequest,
		"authorization_pending")
}

func TestDeviceAuthorizationRefuses(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	tests := []struct {
		name   string
		edit   func(url.Values)
		status int
		code   string
	}{
		{"no client", func(form url.Values) { form.Del("client_id") },
			http.StatusUnauthorized, "invalid_client"},
		{"unknown client", func(form url.Values) { form.Set("client_id", "x") },
			http.StatusUnauthorized, "invalid_client"},
		{"other resource", func(form url.Values) {
			form.Set("resource", "https://b.test/api/v1/mcp")
		}, http.StatusBadRequest, "invalid_target"},
		{"no resource", func(form url.Values) { form.Del("resource") },
			http.StatusBadRequest, "invalid_target"},
		{"bad scope", func(form url.Values) { form.Set("scope", "admin") },
			http.StatusBadRequest, "invalid_scope"},
	}
	for _, tt := range tests {
		form := deviceForm("write")
		tt.edit(form)
		t.Run(tt.name, func(t *testing.T) {
			tf.refusedWith(tf.post("/oauth/device_authorization", form),
				tt.status, tt.code)
		})
	}
}

func TestDeviceAuthorizationLimited(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	for range 10 {
		tf.start("read")
	}
	recorder := tf.post("/oauth/device_authorization", deviceForm("read"))
	tf.refusedWith(recorder, http.StatusTooManyRequests, "slow_down")
	if recorder.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
}

func TestDeviceWrongCodes(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	for index := range 10 {
		recorder := tf.enter("BBBB-BBBB")
		if recorder.Code != http.StatusBadRequest || tf.page.Kind != "device" ||
			tf.page.Error == "" {
			t.Fatalf("wrong code %d: status %d, page %+v", index,
				recorder.Code, tf.page)
		}
	}
	// Past ten, even the right code is not looked up.
	if recorder := tf.enter(start.UserCode); recorder.Code !=
		http.StatusTooManyRequests || tf.page.Kind != "device" {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	// The count is the person's, not the site's.
	tf.signInAs("bo")
	if recorder := tf.enter(start.UserCode); recorder.Code != http.StatusOK ||
		tf.page.Kind != "approve" {
		t.Fatalf("status %d, page %+v", recorder.Code, tf.page)
	}
	// And it wears off.
	tf.now = tf.now.Add(10*time.Minute + time.Second)
	tf.signInAs("ana")
	tf.open(tf.start("write"))
}

func TestDevicePageSignsIn(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	tf.session = nil
	path := strings.TrimPrefix(start.VerificationURIComplete, "https://a.test")
	recorder := tf.get(path)
	if recorder.Code != http.StatusSeeOther ||
		recorder.Header().Get("Location") != signInURL ||
		len(tf.signIns) != 1 || tf.signIns[0].returnTo != path {
		t.Fatalf("status %d, sign-ins %+v", recorder.Code, tf.signIns)
	}
	tf.signInAs("ana")
	tf.open(start)
}

func TestDeviceEnterCrossSite(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	request := httptest.NewRequest(http.MethodPost, "/oauth/device",
		strings.NewReader(url.Values{"user_code": {start.UserCode}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	recorder := httptest.NewRecorder()
	tf.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestDeviceMetadata(t *testing.T) {
	t.Parallel()
	read := func(server *oauth.Server) (endpoint string, grants []string) {
		recorder := get(server, "/.well-known/oauth-authorization-server")
		var meta struct {
			Device string   `json:"device_authorization_endpoint"`
			Grants []string `json:"grant_types_supported"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &meta); err != nil {
			t.Fatal(err)
		}
		return meta.Device, meta.Grants
	}
	endpoint, grants := read(newServer(t, ""))
	if endpoint != "" || slices.Contains(grants, deviceGrant) {
		t.Errorf("devices off: %q %v", endpoint, grants)
	}
	settings := config(t, "")
	settings.Devices = true
	server, err := oauth.New(settings)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, grants = read(server)
	if endpoint != "https://a.test/oauth/device_authorization" ||
		!slices.Contains(grants, deviceGrant) {
		t.Errorf("devices on: %q %v", endpoint, grants)
	}
}

func TestDevicesOff(t *testing.T) {
	t.Parallel()
	tf := newTokenFlow(t)
	if recorder := tf.post("/oauth/device_authorization",
		deviceForm("write")); recorder.Code != http.StatusNotFound {
		t.Errorf("device_authorization: status %d", recorder.Code)
	}
	if recorder := tf.get("/oauth/device"); recorder.Code !=
		http.StatusNotFound {
		t.Errorf("device page: status %d", recorder.Code)
	}
	tf.refusedWith(tf.token(url.Values{
		"grant_type": {deviceGrant}, "device_code": {"x"},
		"client_id": {"reg"},
	}), http.StatusBadRequest, "unsupported_grant_type")
	for _, route := range tf.srv.Routes() {
		if strings.Contains(route.Pattern, "device") {
			t.Errorf("route %+v", route)
		}
	}
}

func TestDeviceRegistration(t *testing.T) {
	t.Parallel()
	const body = `{"client_name":"Script",` +
		`"grant_types":["` + deviceGrant + `","refresh_token"],` +
		`"token_endpoint_auth_method":"none"}`
	register := func(tf *tokenFlow) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/oauth/register",
			strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		tf.mux.ServeHTTP(recorder, request)
		return recorder
	}
	if recorder := register(newTokenFlow(t)); recorder.Code !=
		http.StatusBadRequest {
		t.Errorf("devices off: status %d: %s", recorder.Code, recorder.Body)
	}

	tf := newDeviceFlow(t)
	recorder := register(tf)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	var client struct {
		ID        string   `json:"client_id"`
		Redirects []string `json:"redirect_uris"`
		Grants    []string `json:"grant_types"`
		Responses []string `json:"response_types"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &client); err != nil {
		t.Fatal(err)
	}
	if len(client.Redirects) != 0 || len(client.Responses) != 0 ||
		!slices.Equal(client.Grants, []string{"refresh_token", deviceGrant}) {
		t.Errorf("client %+v", client)
	}
	form := deviceForm("read")
	form.Set("client_id", client.ID)
	recorder = tf.post("/oauth/device_authorization", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	// With no redirect, the code flow has nowhere to send it.
	query := params()
	query.Set("client_id", client.ID)
	tf.page = nil
	if recorder := tf.authorize(query); recorder.Code == http.StatusOK &&
		tf.page != nil && tf.page.Kind == "approve" {
		t.Error("a device client reached the code flow's approve page")
	}
}

func TestDeviceRoutes(t *testing.T) {
	t.Parallel()
	settings := config(t, "")
	settings.Devices = true
	server, err := oauth.New(settings)
	if err != nil {
		t.Fatal(err)
	}
	var browser, device []string
	for _, route := range server.Routes() {
		if route.Browser {
			browser = append(browser, route.Method+" "+route.Pattern)
		}
		if strings.Contains(route.Pattern, "device") {
			device = append(device, route.Method+" "+route.Pattern)
		}
	}
	if got := strings.Join(browser, " "); got != "GET /oauth/authorize "+
		"POST /oauth/authorize GET /oauth/device POST /oauth/device" {
		t.Errorf("browser routes %s", got)
	}
	if len(device) != 3 {
		t.Errorf("device routes %v", device)
	}
}

// The verification address only fills the field, whoever links to it:
// a link never reaches the approval, and never spends the person's
// tries.
func TestDeviceLinkOnlyFills(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	path := strings.TrimPrefix(start.VerificationURIComplete, "https://a.test")
	for _, site := range []string{"", "none", "cross-site", "same-site"} {
		tf.page = nil
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if site != "" {
			request.Header.Set("Sec-Fetch-Site", site)
		}
		recorder := httptest.NewRecorder()
		tf.mux.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK || tf.page.Kind != "device" ||
			tf.page.UserCode != start.UserCode || tf.page.Error != "" {
			t.Fatalf("%q: status %d, page %+v", site, recorder.Code, tf.page)
		}
	}
	for range 20 {
		tf.get("/oauth/device?user_code=BBBB-BBBB")
	}
	tf.open(start)
}

// A poll a little early, as a client at the interval meets jitter, is
// not told to slow down; one well inside the interval is.
func TestDevicePollSlack(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	start := tf.start("write")
	tf.refusedWith(tf.poll(start), http.StatusBadRequest,
		"authorization_pending")
	tf.now = tf.now.Add(4 * time.Second)
	tf.refusedWith(tf.poll(start), http.StatusBadRequest,
		"authorization_pending")
	tf.now = tf.now.Add(3 * time.Second)
	tf.refusedWith(tf.poll(start), http.StatusBadRequest, "slow_down")
}

// deviceAsk asks for a device code from visitor behind one proxy, with
// the given body type.
func (tf *tokenFlow) deviceAsk(
	visitor, kind string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost,
		"/oauth/device_authorization",
		strings.NewReader(deviceForm("read").Encode()))
	request.Header.Set("Content-Type", kind)
	request.RemoteAddr = "10.0.0.1:443"
	request.Header.Set("X-Forwarded-For", visitor)
	recorder := httptest.NewRecorder()
	tf.mux.ServeHTTP(recorder, request)
	return recorder
}

const formKind = "application/x-www-form-urlencoded"

func TestJunkDeviceRequestsDoNotSpendTheLimit(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	for range 10 {
		tf.deviceAsk("203.0.113.66", "text/plain")
	}
	if got := tf.deviceAsk("198.51.100.7", formKind); got.Code !=
		http.StatusOK {
		t.Fatalf("after ten unreadable requests, another got %d %s; "+
			"want 200", got.Code, got.Body)
	}
}

func TestDeviceRequestsOnCarlosCountEachVisitor(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	tf := newDeviceFlow(t)
	for range 10 {
		tf.deviceAsk("203.0.113.66", formKind)
	}
	tf.refusedWith(tf.deviceAsk("203.0.113.66", formKind),
		http.StatusTooManyRequests, "slow_down")
	if got := tf.deviceAsk("198.51.100.7", formKind); got.Code !=
		http.StatusOK {
		t.Fatalf("behind the CARLOS edge, another visitor got %d %s; "+
			"want 200", got.Code, got.Body)
	}
}

func TestRevokingAllEndsAnApprovedDeviceBeforeItsPoll(t *testing.T) {
	t.Parallel()
	tf := newDeviceFlow(t)
	tf.nameClient("Claude Code")
	start := tf.start("write")
	tf.approveDevice(start, "write")
	if _, err := tf.tokens.RevokeAll(t.Context(), "ana"); err != nil {
		t.Fatal(err)
	}
	tf.refusedWith(tf.poll(start), http.StatusBadRequest, "invalid_grant")
}
