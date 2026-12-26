package addresses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stand is a provider that answers what the test says and remembers what
// it was asked.
type stand struct {
	found  []Suggestion
	err    error
	query  Query
	choice Choice
	asked  int
}

func (provider *stand) Suggest(
	_ context.Context, query Query,
) ([]Suggestion, error) {
	provider.query, provider.asked = query, provider.asked+1
	return provider.found, provider.err
}

func (provider *stand) Details(
	_ context.Context, choice Choice,
) (Address, error) {
	provider.choice, provider.asked = choice, provider.asked+1
	return Address{Lines: []string{"5 Quay Street"}}, provider.err
}

func (*stand) Credit() string { return "maps" }

func allowed(*http.Request) bool { return true }

func searching(t *testing.T, options Options) *Search {
	t.Helper()
	if options.Allow == nil {
		options.Allow = allowed
	}
	search, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return search
}

func ask(handler http.HandlerFunc, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	return recorder
}

func TestASearchNeedsAProviderAndALimit(t *testing.T) {
	if _, err := New(Options{Allow: allowed}); err == nil {
		t.Error("a search with no provider was built")
	}
	if _, err := New(Options{Provider: &stand{}}); err == nil {
		t.Error("a search anybody can spend was built")
	}
}

func TestASearchPassesOnWhatWasTyped(t *testing.T) {
	provider := &stand{found: []Suggestion{{"quay", "5 Quay Street"}}}
	search := searching(t, Options{Provider: provider,
		Language: func(*http.Request) string { return "ga" }})
	got := ask(search.Suggest, "/?q=+5+quay+&session=abc-123&country=ie")
	want := Query{"5 quay", "abc-123", "ga", "IE"}
	if provider.query != want {
		t.Errorf("asked for %+v, want %+v", provider.query, want)
	}
	if body := strings.TrimSpace(got.Body.String()); got.Code != 200 ||
		body != `{"suggestions":[{"id":"quay","text":"5 Quay Street"}],`+
			`"credit":"maps"}` {
		t.Errorf("answered %d %s", got.Code, body)
	}
	if kept := got.Header().Get("Cache-Control"); kept != "no-store" {
		t.Errorf("Cache-Control is %q", kept)
	}
}

func TestASearchPassesOnNothingMisshapen(t *testing.T) {
	provider := &stand{}
	search := searching(t, Options{Provider: provider})
	ask(search.Suggest, "/?q="+strings.Repeat("%C3%A9", 200)+
		"&session=a/b&country=Ireland")
	if got := len([]rune(provider.query.Text)); got != mostCharacters {
		t.Errorf("%d characters went on, want %d", got, mostCharacters)
	}
	if provider.query.Session != "" || provider.query.Country != "" {
		t.Errorf("passed on %+v", provider.query)
	}
	ask(search.Suggest, "/?q=abc&session="+strings.Repeat("a", 37))
	if provider.query.Session != "" {
		t.Error("a session longer than a provider takes went on")
	}
	provider.asked = 0
	for _, id := range []string{"", "..", "a/b", "a?key=b", "é",
		strings.Repeat("a", 513)} {
		target := "/?id=" + strings.NewReplacer("/", "%2F", "?", "%3F",
			"é", "%C3%A9").Replace(id)
		if got := ask(search.Details, target); got.Code != 400 {
			t.Errorf("id %q answered %d, want 400", id, got.Code)
		}
	}
	if provider.asked > 0 {
		t.Error("an id that is not one reached the provider")
	}
}

func TestAShortSearchCostsNothing(t *testing.T) {
	provider := &stand{}
	spent := 0
	search := searching(t, Options{Provider: provider,
		Allow: func(*http.Request) bool { spent++; return true }})
	got := ask(search.Suggest, "/?q=%C3%A9%C3%A9+")
	if provider.asked+spent > 0 {
		t.Error("two letters were looked up")
	}
	if body := strings.TrimSpace(got.Body.String()); got.Code != 200 ||
		body != `{"suggestions":[]}` {
		t.Errorf("answered %d %s", got.Code, body)
	}
}

func TestASpentLimitAsksNobody(t *testing.T) {
	provider := &stand{}
	search := searching(t, Options{Provider: provider,
		Allow: func(*http.Request) bool { return false }})
	for target, handler := range map[string]http.HandlerFunc{
		"/?q=5+quay": search.Suggest, "/?id=quay": search.Details} {
		if got := ask(handler, target); got.Code != 429 {
			t.Errorf("%s answered %d, want 429", target, got.Code)
		}
	}
	if provider.asked > 0 {
		t.Error("the provider was asked after the limit")
	}
}

func TestAFailureIsLoggedWithoutTheAddress(t *testing.T) {
	var log bytes.Buffer
	provider := &stand{err: errors.New("it broke")}
	search := searching(t, Options{Provider: provider,
		Logger: slog.New(slog.NewTextHandler(&log, nil))})
	for target, handler := range map[string]http.HandlerFunc{
		"/?q=5+secret": search.Suggest, "/?id=secret": search.Details} {
		if got := ask(handler, target); got.Code != 502 {
			t.Errorf("%s answered %d, want 502", target, got.Code)
		}
	}
	if strings.Count(log.String(), "it broke") != 2 ||
		strings.Contains(log.String(), "secret") {
		t.Errorf("the log says %s", &log)
	}
	log.Reset()
	gone, hangUp := context.WithCancel(context.Background())
	hangUp()
	search.Suggest(httptest.NewRecorder(), httptest.NewRequestWithContext(
		gone, http.MethodGet, "/?q=5+quay", nil))
	if log.Len() > 0 {
		t.Errorf("a page that moved on was logged: %s", &log)
	}
}

func TestNoMoreThanFiveAreOffered(t *testing.T) {
	provider := &stand{found: make([]Suggestion, 9)}
	got := ask(searching(t, Options{Provider: provider}).Suggest,
		"/?q=5+quay")
	var body suggestions
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Suggestions) != mostSuggestions {
		t.Errorf("%d offered", len(body.Suggestions))
	}
}

const testKey = "test-key"

// places is Google as far as this package can tell.
func googleStand(
	t *testing.T, handler func(http.ResponseWriter, *http.Request, string),
) google {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			if request.Header.Get("X-Goog-Api-Key") != testKey {
				t.Error("the key did not come")
			}
			if strings.Contains(request.URL.String(), testKey) {
				t.Error("the key is in the address, where logs keep it")
			}
			body, _ := io.ReadAll(request.Body)
			handler(response, request, string(body))
		}))
	t.Cleanup(server.Close)
	return googleAt(" "+testKey+"\n", server.URL)
}

func TestGoogleIsAskedForPlaces(t *testing.T) {
	provider := googleStand(t, func(response http.ResponseWriter,
		request *http.Request, body string) {
		if request.Method != "POST" ||
			request.URL.Path != "/v1/places:autocomplete" ||
			body != `{"input":"5 quay","languageCode":"ga",`+
				`"regionCode":"ie","sessionToken":"abc"}` {
			t.Errorf("asked %s %s %s", request.Method, request.URL, body)
		}
		io.WriteString(response, `{"suggestions":[
			{"queryPrediction":{"text":{"text":"quays near me"}}},
			{"placePrediction":{"placeId":"a/b","text":{"text":"No"}}},
			{"placePrediction":{"placeId":"quay",
				"text":{"text":"5 Quay Street, Galway"}}}]}`)
	})
	got, err := provider.Suggest(t.Context(),
		Query{"5 quay", "abc", "ga", "IE"})
	if err != nil || len(got) != 1 ||
		got[0] != (Suggestion{"quay", "5 Quay Street, Galway"}) {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestGoogleIsAskedForAnAddressAndNothingElse(t *testing.T) {
	provider := googleStand(t, func(response http.ResponseWriter,
		request *http.Request, _ string) {
		if got := request.URL.String(); got !=
			"/v1/places/quay?languageCode=ga&sessionToken=abc" {
			t.Errorf("asked %s", got)
		}
		if got := request.Header.Get("X-Goog-FieldMask"); got !=
			"addressComponents,formattedAddress" {
			t.Errorf("asked for %q, which Google bills by", got)
		}
		io.WriteString(response, `{"formattedAddress":"Galway, Ireland",
			"addressComponents":[{"longText":"Ireland","shortText":"IE",
			"types":["country"]}]}`)
	})
	got, err := provider.Details(t.Context(), Choice{"quay", "abc", "ga"})
	if err != nil || got.Country != "IE" || len(got.Lines) != 2 {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := provider.Details(t.Context(),
		Choice{ID: "../other"}); err == nil {
		t.Error("an id that leaves its path was asked for")
	}
}

func TestGooglesOwnWordsAreNeverRepeated(t *testing.T) {
	answers := map[string]func(http.ResponseWriter, *http.Request){
		"refused": func(response http.ResponseWriter, _ *http.Request) {
			http.Error(response, "bad key "+testKey, 403)
		},
		"not JSON": func(response http.ResponseWriter, _ *http.Request) {
			io.WriteString(response, testKey)
		},
		"moved": func(response http.ResponseWriter, request *http.Request) {
			http.Redirect(response, request, "/elsewhere?"+testKey, 302)
		},
	}
	for name, handler := range answers {
		t.Run(name, func(t *testing.T) {
			asked := 0
			provider := googleStand(t, func(response http.ResponseWriter,
				request *http.Request, _ string) {
				asked++
				handler(response, request)
			})
			_, err := provider.Suggest(t.Context(), Query{Text: "5 quay"})
			if err == nil || strings.Contains(err.Error(), testKey) {
				t.Errorf("the error is %v", err)
			}
			if asked != 1 {
				t.Errorf("asked %d times: the key went elsewhere", asked)
			}
		})
	}
	provider := googleAt(testKey, "http://127.0.0.1:1")
	_, err := provider.Suggest(t.Context(), Query{Text: "5 quay"})
	if err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("the error is %v", err)
	}
}
