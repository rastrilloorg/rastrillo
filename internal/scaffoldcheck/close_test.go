package scaffoldcheck

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A new app that stops on an error has opened its database and migrated
// it. SQLite removes the -wal when the last connection closes, so one
// left behind means main exited past the close. Whatever runs after the
// close, such as a replicator's last flush, would be skipped with it.
func TestANewAppClosesItsDatabaseWhenServingFails(t *testing.T) {
	t.Parallel()
	directory := buildableApp(t, "closeapp")
	// generate starts only a main that calls Serve itself, so a main that
	// moves the call to a helper loses its compiled templates.
	generated := run(t, directory, rastrilloBinary, "generate")
	if strings.Contains(generated, "did not run") {
		t.Errorf("generate does not see that main serves:\n%s", generated)
	}
	output := failToServe(t, directory)
	if !strings.Contains(output, "address already in use") {
		t.Fatalf("the app did not fail to listen:\n%s", output)
	}
	if _, err := os.Stat(filepath.Join(directory, "app.db")); err != nil {
		t.Fatalf("the app opened no database: %v\n%s", err, output)
	}
	wal := filepath.Join(directory, "app.db-wal")
	if _, err := os.Stat(wal); err == nil {
		t.Errorf("app.db-wal is left, so main exited without closing "+
			"the database:\n%s", output)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// A close that fails can be the only sign that the last writes went
// nowhere, so main reports it, beside the error that stopped the app or
// alone after an ordinary stop, and exits with an error either way.
func TestANewAppReportsADatabaseThatDidNotClose(t *testing.T) {
	t.Parallel()
	directory := buildableApp(t, "closeapp")
	command := filepath.Join(directory, "cmd", "closeapp")
	main := filepath.Join(command, "main.go")
	source := readFile(t, main)
	if strings.Count(source, "database.Close()") != 1 {
		t.Fatalf("main.go closes its database in another way:\n%s", source)
	}
	write(t, main, strings.Replace(source, "database.Close()",
		"failToClose(database)", 1))
	write(t, filepath.Join(command, "close.go"), failToClose)
	const failure = "the last flush failed"
	output := failToServe(t, directory)
	if !strings.Contains(output, "address already in use") ||
		!strings.Contains(output, failure) {
		t.Errorf("the app did not report both errors:\n%s", output)
	}
	output, err := runIn(directory, "env", "RASTRILLO_SLUG=Not A Slug",
		"timeout", "60", "./app", "-addr", "127.0.0.1:0",
		"-db", filepath.Join(directory, "app.db"))
	if err == nil || !strings.Contains(output, "base path") ||
		!strings.Contains(output, failure) {
		t.Errorf("an app that cannot be built exited with %v, want both "+
			"errors:\n%s", err, output)
	}
	output, err = serveAndStop(t, directory)
	if err == nil || !strings.Contains(output, failure) {
		t.Errorf("a stopped app exited with %v, want an error that says "+
			"%q:\n%s", err, failure, output)
	}
}

// serveAndStop runs the app failToServe built until it serves, then stops
// it as a host does.
func serveAndStop(t *testing.T, directory string) (string, error) {
	t.Helper()
	command := exec.Command("./app",
		"-db", filepath.Join(directory, "app.db"), "-addr", "127.0.0.1:0")
	command.Dir = directory
	stderr, err := command.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	// An app that never serves or never stops must not hang the test.
	kill := time.AfterFunc(time.Minute, func() { command.Process.Kill() })
	defer kill.Stop()
	var output strings.Builder
	lines := bufio.NewScanner(stderr)
	for lines.Scan() {
		fmt.Fprintln(&output, lines.Text())
		if strings.Contains(lines.Text(), "rastrillo: serving") {
			command.Process.Signal(syscall.SIGTERM)
		}
	}
	return output.String(), command.Wait()
}

const failToClose = `package main

import (
	"errors"

	"amadan.net/rastrillo/rastrillo/db"
)

func failToClose(database *db.DB) error {
	return errors.Join(database.Close(), errors.New("the last flush failed"))
}
`

// failToServe builds the app and starts it on an address that is taken,
// and returns what it printed once it has exited with an error.
func failToServe(t *testing.T, directory string) string {
	t.Helper()
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	run(t, directory, "go", "build", "-o", "app", "./cmd/closeapp")
	output, err := runIn(directory, "./app",
		"-db", filepath.Join(directory, "app.db"),
		"-addr", taken.Addr().String())
	if err == nil {
		t.Fatalf("the app exited 0 without an address:\n%s", output)
	}
	return output
}
