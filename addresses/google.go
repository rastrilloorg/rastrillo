package addresses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	googleOrigin = "https://places.googleapis.com"
	// A provider slower than this has nothing to say: the boxes are right
	// there to type in.
	googleTimeout = 3 * time.Second
	googleLargest = 1 << 20
)

type google struct {
	// key is behind a func so that printing a struct that holds this
	// provider, such as an app's settings, never prints the key.
	key    func() string
	origin string
	client *http.Client
}

// Google finds addresses with Google's Places API (New). The key is a
// server key, limited to that API in the Google Cloud console. Google
// asks for its logo beside its suggestions, which the field-address
// partial draws.
func Google(key string) Provider {
	return googleAt(key, googleOrigin)
}

func googleAt(key, origin string) google {
	key = strings.TrimSpace(key)
	return google{key: func() string { return key }, origin: origin,
		client: &http.Client{
			Timeout: googleTimeout,
			// Go repeats a request's own headers to wherever a redirect
			// points, and one of these is the key.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}}
}

func (google) Credit() string { return "google" }

type googleSearch struct {
	Input    string `json:"input"`
	Language string `json:"languageCode,omitempty"`
	Region   string `json:"regionCode,omitempty"`
	Session  string `json:"sessionToken,omitempty"`
}

type googleFound struct {
	Suggestions []struct {
		// Nil for a query such as "pubs near", which is not a place.
		Place *struct {
			ID   string `json:"placeId"`
			Text struct {
				Text string `json:"text"`
			} `json:"text"`
		} `json:"placePrediction"`
	} `json:"suggestions"`
}

func (provider google) Suggest(
	ctx context.Context, query Query,
) ([]Suggestion, error) {
	body, err := json.Marshal(googleSearch{Input: query.Text,
		Language: query.Language, Session: query.Session,
		Region: strings.ToLower(query.Country)})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		provider.origin+"/v1/places:autocomplete", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	var answer googleFound
	if err := provider.ask(request, &answer); err != nil {
		return nil, err
	}
	var found []Suggestion
	for _, each := range answer.Suggestions {
		place := each.Place
		if place != nil && token(place.ID, longestID) &&
			place.Text.Text != "" {
			found = append(found, Suggestion{place.ID, place.Text.Text})
		}
	}
	return found, nil
}

func (provider google) Details(
	ctx context.Context, choice Choice,
) (Address, error) {
	if !token(choice.ID, longestID) {
		return Address{}, errors.New("rastrillo/addresses: the id is not " +
			"one Google gave; pass a Suggestion's ID")
	}
	params := url.Values{}
	if choice.Language != "" {
		params.Set("languageCode", choice.Language)
	}
	if choice.Session != "" {
		params.Set("sessionToken", choice.Session)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		provider.origin+"/v1/places/"+choice.ID+"?"+params.Encode(), nil)
	if err != nil {
		return Address{}, err
	}
	// Google bills by the fields asked for.
	request.Header.Set("X-Goog-FieldMask",
		"addressComponents,formattedAddress")
	var answer googlePlace
	if err := provider.ask(request, &answer); err != nil {
		return Address{}, err
	}
	return answer.address(), nil
}

// ask says nothing of a failure but its kind: Google's own words, and a
// transport error's, can repeat the request.
func (provider google) ask(request *http.Request, into any) error {
	request.Header.Set("X-Goog-Api-Key", provider.key())
	response, err := provider.client.Do(request)
	var timeout interface{ Timeout() bool }
	switch {
	case errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("Google took too long")
	case err != nil:
		return errors.New("Google could not be reached")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Google answered %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, googleLargest))
	if err != nil {
		return errors.New("the answer from Google broke off")
	}
	if json.Unmarshal(body, into) != nil {
		return errors.New("Google answered something that is not JSON")
	}
	return nil
}
