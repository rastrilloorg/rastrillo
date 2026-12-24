package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/html"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
)

const (
	origin     = "http://probe.test"
	urlencoded = "application/x-www-form-urlencoded"
)

// probe is the whole app behind a real server, as Serve would run it.
type probe struct {
	t        *testing.T
	address  string
	database *db.DB
	log      *logText
}

func start(t *testing.T) *probe {
	t.Helper()
	return startWith(t, ErrorPage)
}

func startWith(t *testing.T, errorPage rastrillo.ErrorPageFunc) *probe {
	t.Helper()
	log := &logText{}
	logger := slog.New(slog.NewTextHandler(log, nil))
	database := openDatabase(t, filepath.Join(t.TempDir(), "probe.db"))
	options := settings(logger)
	options.DBPath = ""
	options.ErrorPage = errorPage
	mux, err := New(database, origin, "1", logger)
	if err != nil {
		t.Fatal(err)
	}
	options.Mux = mux
	handler, stop, err := rastrillo.Handler(options)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(func() {
		server.Close()
		stop()
	})
	return &probe{t: t, address: server.URL, database: database, log: log}
}

func openDatabase(t *testing.T, path string) *db.DB {
	t.Helper()
	database, err := db.Open(path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func (probe *probe) count(query string, values ...any) int {
	probe.t.Helper()
	var count int
	err := probe.database.Writer().QueryRow(query, values...).Scan(&count)
	if err != nil {
		probe.t.Fatal(err)
	}
	return count
}

// logText collects a log that several requests write at once.
type logText struct {
	mutex sync.Mutex
	text  bytes.Buffer
}

func (log *logText) Write(line []byte) (int, error) {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	return log.text.Write(line)
}

func (log *logText) lineWith(text string) string {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	for line := range strings.Lines(log.text.String()) {
		if strings.Contains(line, text) {
			return line
		}
	}
	return ""
}

// browser keeps cookies and follows no redirect.
type browser struct {
	probe  *probe
	client *http.Client
}

func (probe *probe) browser() *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		probe.t.Fatal(err)
	}
	return &browser{probe, &http.Client{Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

func (probe *probe) signedIn(subject string) *browser {
	probe.t.Helper()
	browser := probe.browser()
	browser.post("/probe/sign-in", url.Values{"subject": {subject}}).
		wants(http.StatusSeeOther)
	return browser
}

// send makes a request from the app's own pages, unless a header given
// here says otherwise. Headers are pairs of a name and a value.
func (browser *browser) send(
	method, path, body string, headers ...string,
) *reply {
	probe := browser.probe
	probe.t.Helper()
	request, err := http.NewRequest(
		method, probe.address+path, strings.NewReader(body))
	if err != nil {
		probe.t.Fatal(err)
	}
	request.Host = strings.TrimPrefix(origin, "http://")
	request.Header.Set("Origin", origin)
	request.Header.Set("Content-Type", urlencoded)
	for index := 0; index < len(headers); index += 2 {
		request.Header.Set(headers[index], headers[index+1])
	}
	response, err := browser.client.Do(request)
	if err != nil {
		probe.t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		probe.t.Fatal(err)
	}
	return &reply{probe.t, method + " " + path, response, string(content)}
}

func (browser *browser) get(path string, headers ...string) *reply {
	browser.probe.t.Helper()
	return browser.send(http.MethodGet, path, "", headers...)
}

func (browser *browser) post(path string, fields url.Values) *reply {
	browser.probe.t.Helper()
	return browser.send(http.MethodPost, path, fields.Encode())
}

type reply struct {
	t       *testing.T
	request string
	*http.Response
	body string
}

func (reply *reply) wants(status int) *reply {
	reply.t.Helper()
	if reply.StatusCode != status {
		reply.t.Fatalf("%s: status %d, want %d: %s",
			reply.request, reply.StatusCode, status, reply.body)
	}
	return reply
}

func (reply *reply) wantsHeader(name, want string) *reply {
	reply.t.Helper()
	if got := reply.Header.Get(name); got != want {
		reply.t.Errorf("%s: %s is %q, want %q",
			reply.request, name, got, want)
	}
	return reply
}

// elements parses the page as a browser does, which drops a line break
// straight after <textarea>, and finds what has the attribute.
func (reply *reply) elements(attribute string) []*html.Node {
	reply.t.Helper()
	page, err := html.Parse(strings.NewReader(reply.body))
	if err != nil {
		reply.t.Fatal(err)
	}
	var found []*html.Node
	for node := range page.Descendants() {
		if _, has := attributeOf(node, attribute); has {
			found = append(found, node)
		}
	}
	return found
}

// texts is the text of each element that has the attribute.
func (reply *reply) texts(attribute string) []string {
	reply.t.Helper()
	texts := []string{}
	for _, node := range reply.elements(attribute) {
		texts = append(texts, textOf(node))
	}
	return texts
}

// field is what the form's control of that name holds.
func (reply *reply) field(name string) string {
	reply.t.Helper()
	for _, node := range reply.elements("name") {
		if named, _ := attributeOf(node, "name"); named != name {
			continue
		}
		if node.Data == "textarea" {
			return textOf(node)
		}
		value, _ := attributeOf(node, "value")
		return value
	}
	reply.t.Fatalf("%s: no field %s in %s", reply.request, name, reply.body)
	return ""
}

func attributeOf(node *html.Node, name string) (string, bool) {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val, true
		}
	}
	return "", false
}

func textOf(node *html.Node) string {
	var text strings.Builder
	for inner := range node.Descendants() {
		if inner.Type == html.TextNode {
			text.WriteString(inner.Data)
		}
	}
	return text.String()
}
