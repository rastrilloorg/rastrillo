package latebody

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Stall posts the start of a form to handler over a connection, sends
// nothing more, and returns the status of the answer. The body fails as it
// does in an app when a client falls silent, only sooner.
func Stall(
	t testing.TB, handler http.Handler, contentType, start string,
) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		control := http.NewResponseController(response)
		soon := time.Now().Add(100 * time.Millisecond)
		if err := control.SetReadDeadline(soon); err != nil {
			t.Error(err)
		}
		handler.ServeHTTP(response, request)
	}))
	defer server.Close()
	client, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprintf(client, "POST / HTTP/1.1\r\nHost: app.test\r\n"+
		"Content-Type: %s\r\nContent-Length: %d\r\n\r\n%s",
		contentType, len(start)+10, start)
	answer, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	return answer.StatusCode
}

// Multipart is the content type of the form that Parts makes.
const Multipart = "multipart/form-data; boundary=edge"

// Parts is a multipart form of one field, up to its closing boundary.
func Parts(name, value string) string {
	return "--edge\r\nContent-Disposition: form-data; name=\"" + name +
		"\"\r\n\r\n" + value + "\r\n"
}

// PartsEnd closes the form that Parts makes.
const PartsEnd = "--edge--\r\n"
