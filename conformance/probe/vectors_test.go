package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"

	vectorfiles "amadan.net/rastrillo/spec/vectors"
)

var errLate = errors.New("no answer in time")

type vector struct {
	Name, Kind string
	In         json.RawMessage
	Out        any
	Refused    bool
}

func TestEverySharedVectorIsAnswered(t *testing.T) {
	paths, err := fs.Glob(vectorfiles.Files, "core/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no vectors: %v", err)
	}
	asked := map[string]bool{}
	for _, path := range paths {
		for _, vector := range readVectors(t, path) {
			asked[vector.Kind] = true
			t.Run(vector.Kind+"/"+vector.Name, func(t *testing.T) {
				wantAnswer(t, vector)
			})
		}
	}
	for kind := range solvers {
		if !asked[kind] {
			t.Errorf("no vector asks for %s", kind)
		}
	}
}

func readVectors(t *testing.T, path string) []vector {
	t.Helper()
	source, err := vectorfiles.Files.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var vectors []vector
	if err := json.Unmarshal(source, &vectors); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return vectors
}

func wantAnswer(t *testing.T, vector vector) {
	t.Helper()
	want := map[string]any{"id": vector.Name, "out": vector.Out}
	if vector.Refused {
		want = map[string]any{"id": vector.Name, "refused": true}
	}
	if got := ask(t, vector); !reflect.DeepEqual(got, want) {
		t.Errorf("the answer is %v, want %v", got, want)
	}
}

// ask sends one question through the protocol, so that the answer has
// the members the kit would see.
func ask(t *testing.T, vector vector) map[string]any {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"id": vector.Name, "kind": vector.Kind, "in": vector.In})
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := answerVectors(bytes.NewReader(line), &output); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("the answer is %s: %v", output.String(), err)
	}
	return got
}

func TestAKindTheProbeDoesNotKnowIsUnsupported(t *testing.T) {
	got := ask(t, vector{Name: "one", Kind: "no-such-kind",
		In: json.RawMessage(`{}`)})
	want := map[string]any{"id": "one", "unsupported": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the answer is %v, want %v", got, want)
	}
}

// The kit gives the first answer 10 seconds and each later one 5, and asks
// nothing more until it has it, so an answer held back would stop both.
func TestEachAnswerIsWrittenBeforeTheNextQuestion(t *testing.T) {
	questions, ask := io.Pipe()
	answers, answer := io.Pipe()
	hangUp := func() {
		questions.CloseWithError(errLate)
		answers.CloseWithError(errLate)
	}
	// Also when an assertion fails, or answerVectors would wait for good.
	defer hangUp()
	done := make(chan error, 1)
	go func() { done <- answerVectors(questions, answer) }()
	lines := bufio.NewReader(answers)
	for _, limit := range []time.Duration{
		10 * time.Second, 5 * time.Second, 5 * time.Second,
	} {
		late := time.AfterFunc(limit, hangUp)
		io.WriteString(ask,
			`{"id":"x","kind":"form-text","in":{"value":" a "}}`+"\n")
		line, err := lines.ReadString('\n')
		late.Stop()
		if want := `{"id":"x","out":"a"}` + "\n"; line != want {
			t.Fatalf("the answer is %q (%v), want %q", line, err, want)
		}
	}
	defer time.AfterFunc(5*time.Second, hangUp).Stop()
	ask.Close()
	if err := <-done; err != nil {
		t.Errorf("the end of the questions is an error: %v", err)
	}
}

func TestAnAnswerLineHoldsAtMostOneMebibyte(t *testing.T) {
	// The value of the longest answer whose line is exactly 1 MiB.
	fits := longestAnswer - len(`{"id":"x","out":""}`+"\n")
	for _, length := range []int{fits, fits + 1} {
		question := `{"id":"x","kind":"form-textarea","in":{"value":"` +
			strings.Repeat("a", length) + `"}}`
		var output bytes.Buffer
		err := answerVectors(strings.NewReader(question), &output)
		if length == fits && (err != nil || output.Len() != longestAnswer) {
			t.Errorf("a line of 1 MiB: %d bytes, %v", output.Len(), err)
		}
		if length > fits && (err == nil || output.Len() != 0) {
			t.Errorf("a line over 1 MiB: %d bytes, %v", output.Len(), err)
		}
	}
}
