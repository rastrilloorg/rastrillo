package addresses

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	// Fewer characters match half a country and cost as much.
	fewestCharacters = 3
	// No line of an address is longer; a paragraph pasted by mistake is.
	mostCharacters  = 120
	mostSuggestions = 5
	longestSession  = 36
	longestID       = 512
)

// Options is what a Search needs. Provider and Allow are required.
type Options struct {
	Provider Provider
	// Allow says whether this request may spend a lookup. Every one can
	// cost money, so count them here, with package ratelimit, by whoever
	// is signed in. False is answered 429.
	Allow func(request *http.Request) bool
	// Language is the one to answer in, such as rastrillo.LocaleFrom.
	// Without it, answers are in English.
	Language func(request *http.Request) string
	// Logger hears of failures, never of what was typed. Without it,
	// slog.Default does.
	Logger *slog.Logger
}

// Search answers the two addresses the page asks: Suggest and Details.
type Search struct{ options Options }

// New builds a Search. Mount both of its handlers behind the same
// sign-in as the form they serve.
func New(options Options) (*Search, error) {
	switch {
	case options.Provider == nil:
		return nil, errors.New("rastrillo/addresses: Options.Provider is " +
			"nil; pass one, such as addresses.Google(key), or mount no " +
			"search at all")
	case options.Allow == nil:
		return nil, errors.New("rastrillo/addresses: Options.Allow is nil; " +
			"say who may search and how often, because each search can " +
			"cost money")
	}
	if options.Language == nil {
		options.Language = func(*http.Request) string { return "en" }
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	return &Search{options: options}, nil
}

type suggestions struct {
	Suggestions []Suggestion `json:"suggestions"`
	Credit      string       `json:"credit,omitempty"`
}

// Suggest answers GET ?q=&session=&country= with the addresses found.
func (search *Search) Suggest(
	response http.ResponseWriter, request *http.Request,
) {
	asked := request.URL.Query()
	text := clip(strings.TrimSpace(asked.Get("q")))
	if utf8.RuneCountInString(text) < fewestCharacters {
		answer(response, http.StatusOK, suggestions{[]Suggestion{}, ""})
		return
	}
	if !search.options.Allow(request) {
		answer(response, http.StatusTooManyRequests, struct{}{})
		return
	}
	found, err := search.options.Provider.Suggest(request.Context(), Query{
		Text:     text,
		Session:  session(asked.Get("session")),
		Language: search.options.Language(request),
		Country:  countryCode(asked.Get("country")),
	})
	if err != nil {
		search.failed(response, request, "suggest", err)
		return
	}
	out := suggestions{Suggestions: []Suggestion{}}
	out.Suggestions = append(out.Suggestions,
		found[:min(len(found), mostSuggestions)]...)
	if len(found) > 0 {
		out.Credit = search.options.Provider.Credit()
	}
	answer(response, http.StatusOK, out)
}

// Details answers GET ?id=&session= with the address somebody chose.
func (search *Search) Details(
	response http.ResponseWriter, request *http.Request,
) {
	asked := request.URL.Query()
	id := asked.Get("id")
	if !token(id, longestID) {
		answer(response, http.StatusBadRequest, struct{}{})
		return
	}
	if !search.options.Allow(request) {
		answer(response, http.StatusTooManyRequests, struct{}{})
		return
	}
	found, err := search.options.Provider.Details(request.Context(), Choice{
		ID:       id,
		Session:  session(asked.Get("session")),
		Language: search.options.Language(request),
	})
	if err != nil {
		search.failed(response, request, "details", err)
		return
	}
	answer(response, http.StatusOK, found)
}

// failed is a 502, which the page takes as nothing found. A page that has
// moved on to a newer search hung up on this one, and that is not news.
func (search *Search) failed(
	response http.ResponseWriter, request *http.Request, what string, err error,
) {
	if request.Context().Err() == nil {
		search.options.Logger.Warn("address search failed",
			"asking", what, "err", err)
	}
	answer(response, http.StatusBadGateway, struct{}{})
}

// answer never lets one person's search be kept by a cache.
func answer(response http.ResponseWriter, status int, body any) {
	response.Header().Set("Content-Type", "application/json")
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(body)
}

func clip(text string) string {
	if utf8.RuneCountInString(text) <= mostCharacters {
		return text
	}
	return string([]rune(text)[:mostCharacters])
}

// session is the page's token, or "" when it is not in the shape a
// provider takes: a search without one still works.
func session(sent string) string {
	if !token(sent, longestSession) {
		return ""
	}
	return sent
}

// token reports whether text is letters, digits, "-" and "_". An id goes
// into the path of a request that carries the key, so anything else is
// refused, not escaped.
func token(text string, longest int) bool {
	if text == "" || len(text) > longest {
		return false
	}
	for _, char := range text {
		if !letter(char) && (char < '0' || char > '9') &&
			char != '-' && char != '_' {
			return false
		}
	}
	return true
}

func letter(char rune) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

// countryCode is sent as two capitals, or "" when it is not a code.
func countryCode(sent string) string {
	if len(sent) != 2 || !letter(rune(sent[0])) || !letter(rune(sent[1])) {
		return ""
	}
	return strings.ToUpper(sent)
}
