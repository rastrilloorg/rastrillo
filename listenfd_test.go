package rastrillo

import (
	"bufio"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"syscall"
	"testing"
)

const listenerPassed = "RASTRILLO_TEST_PASSED_LISTENER"

// While any copy of the descriptor is open the kernel accepts connections,
// and nobody answers them: whoever connects waits for nothing.
func TestClosingAPassedListenerRefusesNewConnections(t *testing.T) {
	if os.Getenv(listenerPassed) != "" {
		closePassedListener(t)
		waitForParent("closed\n")
		return
	}
	conn, err := net.Dial("tcp", startWithListener(t))
	if err == nil {
		_ = conn.Close()
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("dial after the listener closed = %v, want it refused", err)
	}
}

// Once the listener is taken, the system gives its number to the next file
// the app opens. A second Serve would serve on that file, or close it.
func TestAPassedListenerIsTakenOnce(t *testing.T) {
	if os.Getenv(listenerPassed) == "" {
		startWithListener(t)
		return
	}
	closePassedListener(t)
	path := t.TempDir() + "/data"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Fd() != 3 {
		t.Fatalf("the file is descriptor %d, want 3", file.Fd())
	}
	_, err = listen("", "")
	if err == nil || !strings.Contains(err.Error(), "LISTEN_FDS") {
		t.Errorf("the second listen = %v, want an error on LISTEN_FDS", err)
	}
	if _, err := file.WriteString("kept"); err != nil {
		t.Errorf("the app's own file after that: %v", err)
	}
	if !t.Failed() {
		waitForParent("closed\n")
	}
}

// closePassedListener takes the listener in the child and closes it. The
// collector is off, because it closes a descriptor that was left open.
func closePassedListener(t *testing.T) {
	t.Helper()
	debug.SetGCPercent(-1)
	listener, err := listen("", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

// waitForParent tells the parent that the child got here, and keeps the
// child alive until the parent is done.
func waitForParent(said string) {
	_, _ = os.Stdout.WriteString(said)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// startWithListener runs this test again in a child that gets a listener
// as descriptor 3. It returns the listener's address once the child has
// closed it, and the test's cleanup ends the child.
func startWithListener(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	file, err := listener.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), listenerPassed+"=1",
		"LISTEN_FDS=1", "LISTEN_PID=")
	child.ExtraFiles = []*os.File{file}
	input, inputErr := child.StdinPipe()
	output, outputErr := child.StdoutPipe()
	if err := errors.Join(inputErr, outputErr, child.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := errors.Join(input.Close(), child.Wait()); err != nil {
			t.Errorf("the child: %v", err)
		}
	})
	if err := errors.Join(file.Close(), listener.Close()); err != nil {
		t.Fatal(err)
	}
	said := bufio.NewReader(output)
	line, err := said.ReadString('\n')
	if err != nil || line != "closed\n" {
		rest, _ := io.ReadAll(said)
		t.Fatalf("the child said %q (%v), want closed", line+string(rest), err)
	}
	return listener.Addr().String()
}
