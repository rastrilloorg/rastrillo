package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/flash"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// longestAnswer is 1 MiB, with the line break.
const longestAnswer = 1 << 20

type question struct {
	ID, Kind string
	In       json.RawMessage
}

// answer holds exactly one of Out, Refused and Unsupported.
type answer struct {
	ID          string `json:"id"`
	Out         any    `json:"out,omitempty"`
	Refused     bool   `json:"refused,omitempty"`
	Unsupported bool   `json:"unsupported,omitempty"`
}

type flashMessage struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// errRefused is an input that Rastrillo turns away.
var errRefused = errors.New("refused")

// solvers has one function for each kind of question.
var solvers = map[string]func(in json.RawMessage) (any, error){
	"return-to": solver(func(in struct{ To, Fallback string }) (any, error) {
		return sessions.SafeReturnTo(in.To, in.Fallback), nil
	}),
	"token-hash": solver(func(in struct{ Token string }) (any, error) {
		return sessions.HashToken(in.Token), nil
	}),
	"flash-encode": solver(encodeFlash),
	"flash-decode": solver(decodeFlash),
	"migration-checksum": solver(func(in struct{ SQL string }) (any, error) {
		return migrate.Checksum(in.SQL), nil
	}),
	"asset-hash": solver(assetHash),
	"asset-path": solver(func(in assetFile) (any, error) {
		return assetPath(in)
	}),
	"form-text":     solver(formValue(form.Text)),
	"form-textarea": solver(formValue(form.Textarea)),
}

// answerVectors answers one question at a time, each before it reads the
// next, because the kit waits for an answer before it asks again.
func answerVectors(input io.Reader, output io.Writer) error {
	questions := json.NewDecoder(input)
	for {
		var asked question
		err := questions.Decode(&asked)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := answerOne(output, asked); err != nil {
			return err
		}
	}
}

func answerOne(output io.Writer, asked question) error {
	given, err := solve(asked)
	if err != nil {
		return err
	}
	line, err := json.Marshal(given)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if len(line) > longestAnswer {
		return fmt.Errorf("the answer to %s takes %d bytes, over the %d "+
			"that the kit reads", asked.ID, len(line), longestAnswer)
	}
	_, err = output.Write(line)
	return err
}

func solve(asked question) (answer, error) {
	solve, known := solvers[asked.Kind]
	if !known {
		return answer{ID: asked.ID, Unsupported: true}, nil
	}
	out, err := solve(asked.In)
	if errors.Is(err, errRefused) {
		return answer{ID: asked.ID, Refused: true}, nil
	}
	return answer{ID: asked.ID, Out: out}, err
}

func solver[In any](
	solve func(in In) (any, error),
) func(in json.RawMessage) (any, error) {
	return func(raw json.RawMessage) (any, error) {
		var in In
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return solve(in)
	}
}

func encodeFlash(in flashMessage) (any, error) {
	recorder := httptest.NewRecorder()
	flash.Set(recorder, httptest.NewRequest(http.MethodPost, "/", nil),
		in.Kind, in.Message)
	return recorder.Result().Cookies()[0].Value, nil
}

func decodeFlash(in struct{ Value string }) (any, error) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	// Not AddCookie, which would mend a malformed value on its way in.
	request.Header.Set("Cookie", "rastrillo_flash="+in.Value)
	shown, ok := flash.Take(httptest.NewRecorder(), request)
	if !ok {
		return nil, errRefused
	}
	return flashMessage(shown), nil
}

type assetFile struct{ Path, Bytes string }

func assetHash(in struct{ Bytes string }) (any, error) {
	linked, err := assetPath(assetFile{"/static/file", in.Bytes})
	return strings.TrimPrefix(linked, "/static/file."), err
}

func assetPath(file assetFile) (string, error) {
	content, err := hex.DecodeString(file.Bytes)
	if err != nil {
		return "", err
	}
	name := strings.TrimPrefix(file.Path, "/")
	tree := fstest.MapFS{name: &fstest.MapFile{Data: content}}
	return rastrillo.NewAssets(tree).Path(name), nil
}

func formValue(
	kind form.Kind,
) func(in struct{ Value string }) (any, error) {
	return func(in struct{ Value string }) (any, error) {
		body := url.Values{"field": {in.Value}}.Encode()
		request := httptest.NewRequest(http.MethodPost, "/",
			strings.NewReader(body))
		request.Header.Set("Content-Type",
			"application/x-www-form-urlencoded")
		parsed := form.Parse(request, form.Field{Name: "field", Kind: kind})
		return parsed.String("field"), nil
	}
}
