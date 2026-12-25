package view_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/view"
)

const parts = "--edge\r\nContent-Disposition: form-data; " +
	"name=\"title\"\r\n\r\nhello\r\n"

func TestReadFormReadsAMultipartForm(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(parts+"--edge--\r\n"))
	request.Header.Set("Content-Type", "multipart/form-data; boundary=edge")
	if status, says := read(t, request); status != 200 || says != "hello" {
		t.Errorf("%d %q, want 200 hello", status, says)
	}
}

func TestReadFormRefusesHalfAMultipartForm(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(parts))
	request.Header.Set("Content-Type", "multipart/form-data; boundary=edge")
	if view.ReadForm(httptest.NewRecorder(), request) {
		t.Error("half a form was read as a whole one")
	}
}
