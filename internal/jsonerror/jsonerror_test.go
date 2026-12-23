package jsonerror

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyAClientThatAskedForJSONIsAnswered(t *testing.T) {
	page := httptest.NewRequest("GET", "/", nil)
	page.Header.Set("Accept", "text/html,*/*;q=0.8")
	for _, request := range []*http.Request{nil, page} {
		recorder := httptest.NewRecorder()
		if Write(recorder, request, http.StatusNotFound, "") {
			t.Errorf("answered %v in JSON", request)
		}
		if recorder.Body.Len() != 0 || len(recorder.Header()) != 0 {
			t.Errorf("wrote %q %v without answering",
				recorder.Body, recorder.Header())
		}
	}
}

// Served for real, because a recorder does not hold a body to its
// Content-Length and the client would only see the cut on the wire.
func TestTheAnswerOutlivesALengthTheHandlerSet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			response.Header().Set("Content-Length", "5")
			Write(response, request, http.StatusInternalServerError, "abcdef")
		}))
	defer server.Close()
	request, err := http.NewRequest("GET", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	want := `{"status":500,"ref":"abcdef"}` + "\n"
	if string(body) != want {
		t.Errorf("body = %q, want %q", body, want)
	}
}
