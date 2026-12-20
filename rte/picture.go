package rte

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Pictures enables picture blocks on one multiline field. Build it for
// the current request. A new draft needs a private reference, not a row ID.
//
// Upload is an app path before its base prefix. The endpoint receives
// multipart fields draft and file and returns a Picture as JSON. It must
// authorise the writer, validate the bytes and keep draft files private.
//
// Resolve checks ownership and draft membership on every read. A ref or
// draft sent by the browser proves neither. Render is trusted app code.
// Use html/template to escape the description and any derived URLs.
type Pictures struct {
	Upload     string
	Draft      string
	RequireAlt bool
	Resolve    func(ref string) (Picture, error)
	Render     func(Picture) template.HTML
}

// Picture describes an upload or an authorised catalogue result. Preview
// is an authenticated app path. Only Ref and Alt go in the stored value.
// The writer can change the suggested Alt independently for each use.
type Picture struct {
	Ref     string `json:"ref"`
	Preview string `json:"preview"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Alt     string `json:"alt"`
}

// Value keeps the checked pictures in reading order so an app can attach
// them in the transaction that saves Stored, without parsing HTML again.
type Value struct {
	Stored   string
	Pictures []Picture
}

var (
	ErrPicture     = errors.New("rte: check the draft and picture reference")
	ErrDescription = errors.New("rte: check the picture description")
	ErrUpload      = errors.New("rte: finish or remove unfinished uploads")
)

var pictureAtom = Atom{Name: "picture", Block: true, Attrs: []string{"ref"}}

var (
	pictureRef  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)
	picturePath = regexp.MustCompile(`^/[a-zA-Z0-9._~/-]+$`)
)

// The browser prefixes both paths. Even a same-origin path containing
// traversal or encoded separators could leave the app's mount.
func localPicturePath(value string) bool {
	return picturePath.MatchString(value) && path.Clean(value) == value &&
		value != "/"
}

func (pictures *Pictures) check(field Field) error {
	switch {
	case field.Single:
		return errors.New("rte: use a multiline field for pictures")
	case field.Format != HTML && field.Format != Markdown:
		return errors.New("rte: use HTML or Markdown for pictures")
	case !localPicturePath(pictures.Upload):
		return errors.New("rte: set Pictures.Upload to a local app path")
	case strings.TrimSpace(pictures.Draft) == "" ||
		strings.ContainsAny(pictures.Draft, "\r\n\x00") ||
		!utf8.ValidString(pictures.Draft):
		return errors.New("rte: set Pictures.Draft to a draft reference")
	case pictures.Resolve == nil || pictures.Render == nil:
		return errors.New("rte: supply Pictures.Resolve and Pictures.Render")
	}
	return nil
}

// Read accepts the actual POST fields. Direct form.submit() bypasses
// the browser's submit handler, so the incomplete flag also travels
// with the form. Lookups and description checks run independently of it.
func (field Field) Read(request *http.Request, name string) (Value, error) {
	return field.submission(request, name, request.PostFormValue(name))
}

func (field Field) submission(request *http.Request, name, raw string) (
	Value, error,
) {
	if pictures := field.Pictures; pictures != nil {
		if request.PostFormValue(name+EditorMark+".incomplete") != "" {
			return Value{}, ErrUpload
		}
		if request.PostFormValue(name+".draft") != pictures.Draft {
			return Value{}, ErrPicture
		}
	}
	if field.Format == HTML && request.PostFormValue(name+EditorMark) != "1" {
		raw = typedEscaper.Replace(raw)
	}
	return field.Parse(raw)
}

// Parse normalises a stored value or an import. A refusal returns no
// partial document, so keep the input to show again on a refused form.
func (field Field) Parse(stored string) (Value, error) {
	doc, pictures, err := field.checkedDocument(stored)
	if err != nil {
		return Value{}, err
	}
	if wordless(doc) {
		return Value{}, nil
	}
	return Value{Stored: field.write(doc), Pictures: pictures}, nil
}

func (field Field) checkedDocument(stored string) ([]line, []Picture, error) {
	doc, err := field.read(stored)
	if err != nil {
		return nil, nil, err
	}
	pictures, err := field.resolve(doc)
	return doc, pictures, err
}

// Check the whole document before calling even the first renderer.
// An unavailable picture must stop a send, including on an old row.
func (field Field) resolve(doc []line) ([]Picture, error) {
	if field.Pictures == nil {
		return nil, nil
	}
	if err := field.Check(); err != nil {
		return nil, err
	}
	found := make(map[string]Picture)
	var ordered []Picture
	for _, block := range doc {
		if !isPicture(block) {
			continue
		}
		alt := block.atom.text
		if strings.ContainsAny(alt, "\r\n\x00") ||
			field.Pictures.RequireAlt && strings.IndexFunc(alt, shows) < 0 {
			return nil, ErrDescription
		}
		ref := block.atom.attrs["ref"]
		picture, ok := found[ref]
		if !ok {
			var err error
			picture, err = field.Pictures.lookup(ref)
			if err != nil {
				return nil, err
			}
			found[ref] = picture
		}
		picture.Alt = alt
		ordered = append(ordered, picture)
	}
	return ordered, nil
}

func isPicture(block line) bool {
	return block.kind == kAtom && block.atom.name == pictureAtom.Name
}

func (pictures *Pictures) lookup(ref string) (Picture, error) {
	if !pictureRef.MatchString(ref) {
		return Picture{}, ErrPicture
	}
	picture, err := pictures.Resolve(ref)
	if err != nil {
		return Picture{}, fmt.Errorf("%w: %w", ErrPicture, err)
	}
	if picture.Ref != ref || !localPicturePath(picture.Preview) ||
		picture.Width < 1 || picture.Height < 1 ||
		picture.Width > math.MaxInt32 || picture.Height > math.MaxInt32 {
		return Picture{}, ErrPicture
	}
	return picture, nil
}

// PicturePreviews supplies the partial with JSON for the references the
// writer can still see. Missing entries remain removable in the editor.
// Never expose a catalogue suggestion in place of the author's words.
func (field Field) PicturePreviews(stored string) string {
	if field.Pictures == nil || field.Check() != nil {
		return "{}"
	}
	previews := map[string]Picture{}
	seen := map[string]bool{}
	doc, err := field.read(stored)
	if err != nil {
		return "{}"
	}
	for _, block := range doc {
		if !isPicture(block) {
			continue
		}
		ref := block.atom.attrs["ref"]
		if seen[ref] {
			continue
		}
		seen[ref] = true
		picture, err := field.Pictures.lookup(ref)
		if err == nil {
			picture.Alt = ""
			previews[ref] = picture
		}
	}
	data, _ := json.Marshal(previews)
	return string(data)
}
