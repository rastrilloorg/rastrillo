package lookagain_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

func post(body io.Reader) *http.Request {
	return httptest.NewRequest(http.MethodPost, "http://app.test/", body)
}

// Some bodies report their end beside the last bytes, others after them,
// and a reader sees neither as whole once the session has ended.
func TestReadRefusesAtTheEnd(t *testing.T) {
	ended := func() (bool, error) { return false, nil }
	for name, body := range map[string]io.Reader{
		"end after the bytes":  strings.NewReader("title=a"),
		"end beside the bytes": iotest.DataErrReader(strings.NewReader("a=b")),
	} {
		request := lookagain.Watch(post(body), 1, ended)
		_, err := io.ReadAll(request.Body)
		if !errors.Is(err, lookagain.ErrEnded) {
			t.Errorf("%s: read says %v, want ErrEnded", name, err)
		}
		if !lookagain.Refused(request) {
			t.Errorf("%s: not told that it ended", name)
		}
	}
}

// A JSON decoder stops at the end of its value, so nothing has looked when
// it is content.
func TestAfterLooksWhenTheReaderStoppedEarly(t *testing.T) {
	request := lookagain.Watch(post(strings.NewReader(`{"a":1} `)), 1,
		func() (bool, error) { return false, nil })
	var into map[string]int
	if err := json.NewDecoder(request.Body).Decode(&into); err != nil {
		t.Fatal(err)
	}
	if lookagain.Refused(request) {
		t.Fatal("looked before the end; this test needs a reader that stops")
	}
	if err := lookagain.After(request); !errors.Is(err, lookagain.ErrEnded) {
		t.Errorf("After = %v, want ErrEnded", err)
	}
}

func TestOneSessionIsLookedUpOnce(t *testing.T) {
	looks := 0
	look := func() (bool, error) { looks++; return true, nil }
	request := lookagain.Watch(post(strings.NewReader("title=a")), 1, look)
	request = lookagain.Watch(request, 1, look)
	if _, err := io.ReadAll(request.Body); err != nil {
		t.Fatal(err)
	}
	if err := lookagain.After(request); err != nil {
		t.Fatal(err)
	}
	if looks != 1 {
		t.Errorf("looked %d times, want once", looks)
	}
}

func TestABodilessRequestIsLeftAlone(t *testing.T) {
	request := post(nil)
	if lookagain.Watch(request, 1, nil) != request {
		t.Error("a request without a body is watched")
	}
	if err := lookagain.After(request); err != nil {
		t.Errorf("After = %v on a request nobody watches", err)
	}
}

func TestQuietReadsOnAndStillTells(t *testing.T) {
	request := lookagain.Watch(post(strings.NewReader("title=a")), 1,
		func() (bool, error) { return false, nil })
	lookagain.Quiet(request)
	text, err := io.ReadAll(request.Body)
	if err != nil || string(text) != "title=a" {
		t.Errorf("read %q, %v; want the whole body", text, err)
	}
	if lookagain.After(request) != nil || !lookagain.Refused(request) {
		t.Error("want no refusal, and Refused to tell")
	}
}

// Nobody has said that the person signed out, so nobody may tell them so.
func TestALookThatFailsIsNotAnEndedSession(t *testing.T) {
	request := lookagain.Watch(post(strings.NewReader("title=a")), 1,
		func() (bool, error) { return true, io.ErrClosedPipe })
	_, err := io.ReadAll(request.Body)
	if errors.Is(err, lookagain.ErrEnded) ||
		!errors.Is(err, lookagain.ErrNotLooked) ||
		!errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("read says %v, want ErrNotLooked and its cause", err)
	}
	if status, _ := lookagain.Answer(err); status !=
		http.StatusInternalServerError {
		t.Errorf("answered with %d, want 500", status)
	}
	if !lookagain.Refused(request) {
		t.Error("the session counts as good though nobody could look")
	}
}
