package rte

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"testing"
)

func pictureField() Field {
	return Field{Pictures: &Pictures{
		Upload: "/drafts/pictures", Draft: "new-7", RequireAlt: true,
		Resolve: func(ref string) (Picture, error) {
			if ref != "first" && ref != "second" {
				return Picture{}, errors.New("outside the current draft")
			}
			return Picture{Ref: ref, Preview: "/private/" + ref, Width: 240,
				Height: 120, Alt: "a proposed description"}, nil
		},
		Render: func(picture Picture) template.HTML {
			return template.HTML(fmt.Sprintf(
				`<img src="%s" width="%d" alt="%s">`,
				template.HTMLEscapeString(picture.Preview), picture.Width,
				template.HTMLEscapeString(picture.Alt)))
		},
	}}
}

func pictureBlock(ref, alt string) string {
	return `<div data-rst-atom="picture" data-ref="` + ref + `">` +
		alt + `</div>`
}

func TestPicturesAreOptInAndNeedALocalAdapter(t *testing.T) {
	source := pictureBlock("first", "Harbour")
	if got := (Field{}).Normalize(source); got != "<p>Harbour</p>" {
		t.Errorf("unconfigured field stored %q", got)
	}
	custom := Field{Atoms: []Atom{{Name: "picture", Block: true}}}
	if err := custom.Check(); err != nil {
		t.Errorf("the app's own atom stopped working: %v", err)
	}
	for _, change := range []func(*Field){
		func(field *Field) { field.Single = true },
		func(field *Field) { field.Atoms = custom.Atoms },
		func(field *Field) { field.Pictures.Draft = "" },
		func(field *Field) { field.Pictures.Resolve = nil },
		func(field *Field) { field.Pictures.Render = nil },
	} {
		field := pictureField()
		change(&field)
		if field.Check() == nil {
			t.Fatal("accepted a conflicting or incomplete picture adapter")
		}
	}
	for _, path := range invalidPicturePaths {
		field := pictureField()
		field.Pictures.Upload = path
		if field.Check() == nil {
			t.Fatal("accepted a non-local or ambiguous upload path")
		}
	}
}

var invalidPicturePaths = []string{
	"", "relative/file", "//cdn.invalid/file", "https://cdn.invalid/file",
	`/\cdn.invalid/file`, "/a/../b", "/a/./b", "/a//b", "/%2e%2e/b",
	"/picture?token=bad", "/picture#fragment", "/picture\n", "data:image/png,",
}

func TestPicturesKeepOnlyReferencesAndDescriptions(t *testing.T) {
	field := pictureField()
	source := `<div data-rst-atom="picture" data-ref="first" ` +
		`data-width="1" data-preview="/other" data-upload="secret" ` +
		`src="extra" style="color:red"><b>Two</b> &amp; one` +
		`<script>ignored</script><img src="/extra"></div>`
	want := pictureBlock("first", "Two &amp; one")
	if got, err := field.Parse(source); err != nil || got.Stored != want {
		t.Fatalf("stored %q, %v, want the checked block %q",
			got.Stored, err, want)
	}
	if got := field.Text(want); got != "Two & one" {
		t.Errorf("the picture's words are %q", got)
	}
	if got, err := field.Parse(want); err != nil || got.Stored != want {
		t.Errorf("a save without edits returned %q, %v", got.Stored, err)
	}
	raw, err := json.Marshal(Picture{
		Ref: "first", Preview: "/private/first",
		Width: 240, Height: 120, Alt: "Boat",
	})
	if err != nil {
		t.Fatal(err)
	}
	const reply = `{"ref":"first","preview":"/private/first",` +
		`"width":240,"height":120,"alt":"Boat"}`
	if string(raw) != reply {
		t.Errorf("upload reply %s, want %s", raw, reply)
	}
}

func TestPicturesAreCheckedInOrderInBothFormats(t *testing.T) {
	for _, format := range []Format{HTML, Markdown} {
		field := pictureField()
		field.Format = format
		t.Run(field.FormatName(), func(t *testing.T) {
			var calls []string
			resolve := field.Pictures.Resolve
			field.Pictures.Resolve = func(ref string) (Picture, error) {
				calls = append(calls, ref)
				return resolve(ref)
			}
			sep := "\n"
			if format == Markdown {
				sep = "\n\n"
			}
			stored := strings.Join([]string{
				pictureBlock("second", "Two"), pictureBlock("first", "One"),
				pictureBlock("second", "Other view"),
			}, sep)
			value, err := field.Parse(stored)
			if err != nil {
				t.Fatal(err)
			}
			if value.Stored != stored || len(value.Pictures) != 3 {
				t.Fatalf("lost or changed pictures in %s: %+v",
					field.FormatName(), value)
			}
			if strings.Join(calls, ",") != "second,first" {
				t.Errorf("lookup order or count wrong: %v", calls)
			}
			for index, alt := range []string{"Two", "One", "Other view"} {
				if got := value.Pictures[index].Alt; got != alt {
					t.Errorf("picture %d description %q, want %q",
						index, got, alt)
				}
			}
		})
	}
}

func TestPicturesAreValidatedBeforeRenderingOrSaving(t *testing.T) {
	field := pictureField()
	draws := 0
	draw := field.Pictures.Render
	field.Pictures.Render = func(picture Picture) template.HTML {
		draws++
		return draw(picture)
	}
	valid := pictureBlock("first", `&lt;boat&gt; "red"`)
	for _, ref := range []string{
		"", "not-mine", "token=bad", "/path", "data:bad",
		"https://cdn.invalid/x", strings.Repeat("x", 257),
	} {
		stored := valid + "\n" + pictureBlock(ref, "Other")
		if value, err := field.Parse(stored); !errors.Is(err, ErrPicture) ||
			value.Stored != "" || len(value.Pictures) != 0 {
			t.Fatal("accepted a picture outside this draft")
		}
		if _, err := field.RenderChecked(stored); !errors.Is(err, ErrPicture) {
			t.Errorf("rendering %q did not fail", ref)
		}
		if field.Render(stored) != "" || field.Text(stored) != "" {
			t.Error("a convenience method returned a partial document")
		}
	}
	if draws != 0 {
		t.Errorf("ran %d renderers on a refused document", draws)
	}
	got, err := field.RenderChecked(valid)
	if err != nil {
		t.Fatal(err)
	}
	const want = `<img src="/private/first" width="240" ` +
		`alt="&lt;boat&gt; &#34;red&#34;">`
	if got != want || draws != 1 {
		t.Errorf("the app drew %q (%d calls), want %q once", got, draws, want)
	}
}

func TestPicturePreviewsOmitCatalogueDescriptions(t *testing.T) {
	field := pictureField()
	raw := field.PicturePreviews(pictureBlock("first", "My harbour"))
	var previews map[string]Picture
	if err := json.Unmarshal([]byte(raw), &previews); err != nil {
		t.Fatal(err)
	}
	first := previews["first"]
	if first.Ref != "first" || first.Preview != "/private/first" {
		t.Fatalf("missing preview metadata in %s", raw)
	}
	if first.Alt != "" {
		t.Fatalf("data-previews included the description %q", first.Alt)
	}
}

func TestPicturesRejectUnusablePreviews(t *testing.T) {
	field := pictureField()
	good, _ := field.Pictures.Resolve("first")
	wrongRef, small, large := good, good, good
	wrongRef.Ref, small.Width, large.Height = "second", 0, -1
	bad := []Picture{wrongRef, small, large}
	for _, path := range invalidPicturePaths {
		preview := good
		preview.Preview = path
		bad = append(bad, preview)
	}
	for _, preview := range bad {
		field.Pictures.Resolve = func(string) (Picture, error) {
			return preview, nil
		}
		stored := pictureBlock("first", "View")
		if _, err := field.Parse(stored); !errors.Is(err, ErrPicture) {
			t.Fatalf("accepted invalid preview %+v", preview)
		}
		if got := field.PicturePreviews(stored); got != "{}" {
			t.Errorf("the editor would load an invalid preview: %q", got)
		}
	}
	stored := pictureBlock("first", "Edited")
	var previews map[string]Picture
	if err := json.Unmarshal([]byte(pictureField().PicturePreviews(stored)),
		&previews); err != nil {
		t.Fatal(err)
	}
	if previews["first"].Preview != "/private/first" {
		t.Error("the field has no authenticated preview on reopen")
	}
}

func TestPictureDescriptionsFollowTheFieldPolicy(t *testing.T) {
	for _, alt := range []string{"", " \t", "&nbsp;", "\u200b", "\u200e"} {
		field := pictureField()
		source := pictureBlock("first", alt)
		if _, err := field.Parse(source); !errors.Is(err, ErrDescription) {
			t.Fatalf("required description %q accepted", alt)
		}
		field.Pictures.RequireAlt = false
		if result, err := field.Parse(source); err != nil ||
			len(result.Pictures) != 1 {
			t.Errorf("optional description %q refused or lost: %v", alt, err)
		}
	}
}

func TestPicturePostsBelongToTheDraftAndRefuseUnfinishedUploads(t *testing.T) {
	field := pictureField()
	for _, draft := range []string{"new-7", "existing-42"} {
		field.Pictures.Draft = draft
		block := pictureBlock("first", "Boat")
		data := url.Values{"body": {block},
			"body.rte": {"1"}, "body.draft": {draft}}
		value, err := field.Read(posted(data), "body")
		if err != nil || value.Stored != block {
			t.Fatalf("draft %s lost its picture: %+v %v", draft, value, err)
		}
		data.Set("body.rte.incomplete", "1")
		_, err = field.Read(posted(data), "body")
		if !errors.Is(err, ErrUpload) {
			t.Error("a direct submission saved an unfinished upload")
		}
		data.Del("body.rte.incomplete")
		data.Set("body.draft", "another-draft")
		_, err = field.Read(posted(data), "body")
		if !errors.Is(err, ErrPicture) {
			t.Error("submitted a picture under another draft")
		}
		data.Set("body.draft", draft)
		data.Del("body.rte")
		value, err = field.Read(posted(data), "body")
		if err != nil || len(value.Pictures) > 0 ||
			!strings.Contains(value.Stored, "&lt;div") {
			t.Error("unmarked source became a picture")
		}
	}
}

func TestPictureRefsAreCheckedBeforeLookup(t *testing.T) {
	field := pictureField()
	called := false
	field.Pictures.Resolve = func(ref string) (Picture, error) {
		called = true
		return Picture{Ref: ref, Preview: "/pictures/1",
			Width: 1, Height: 1}, nil
	}
	for _, ref := range []string{"", "..", "a/b", "token=bad",
		strings.Repeat("x", 257)} {
		_, err := field.Parse(pictureBlock(ref, "Boat"))
		if !errors.Is(err, ErrPicture) || called {
			t.Fatal("passed an invalid picture reference")
		}
	}
}

func TestPictureNormalizersRequireCheckedMethods(t *testing.T) {
	field := pictureField()
	body := "<p>Message</p>\n" + pictureBlock("unavailable", "Sea")
	request := posted(url.Values{"body": {body}, "body.rte": {"1"},
		"body.draft": {field.Pictures.Draft}})
	for _, test := range []struct {
		name, method string
		call         func()
	}{
		{"refused", "Normalize", func() { field.Normalize(body) }},
		{"empty", "Normalize", func() { field.Normalize("") }},
		{"form", "NormalizeFor", func() {
			field.NormalizeFor(request, "body")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer func() {
				got := fmt.Sprint(recover())
				if !strings.Contains(got, "Field."+test.method) ||
					!strings.Contains(got, "Pictures is set") ||
					!strings.Contains(got, "Field.Read") ||
					!strings.Contains(got, "Field.Parse") {
					t.Errorf("expected the cause and both remedies, got %q",
						got)
				}
			}()
			test.call()
		})
	}
	if _, err := field.Read(request, "body"); !errors.Is(err, ErrPicture) {
		t.Fatalf("Read hid the failed lookup: %v", err)
	}
}

func TestPictureImportsRefuseNestedBlocks(t *testing.T) {
	first := pictureBlock("first", "Harbour")
	second := pictureBlock("second", "Market")
	deep := strings.Repeat("<div>", 520) + second +
		strings.Repeat("</div>", 520)
	for _, test := range []struct {
		name   string
		format Format
		source string
	}{
		{"list", HTML, "<ul><li>" + second + "</li></ul>"},
		{"wrapper", HTML, "<div>" + second + "</div>"},
		{"atom", HTML, pictureBlock("first", second)},
		{"deep wrapper", HTML, deep},
		{"Markdown list", Markdown, "- " + second},
		{"Markdown wrapper", Markdown, "<div>" + second + "</div>"},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := pictureField()
			field.Format = test.format
			input := first + "\n" + test.source
			value, err := field.Parse(input)
			if !errors.Is(err, ErrPicture) || value.Stored != "" ||
				len(value.Pictures) != 0 {
				t.Errorf("import returned %q, %v, want ErrPicture",
					value.Stored, err)
			}
			request := posted(url.Values{"body": {input}, "body.rte": {"1"},
				"body.draft": {field.Pictures.Draft}})
			_, err = field.Read(request, "body")
			if !errors.Is(err, ErrPicture) {
				t.Errorf("form returned %v, want ErrPicture", err)
			}
			drawn, err := field.RenderChecked(input)
			if !errors.Is(err, ErrPicture) || drawn != "" ||
				field.Text(input) != "" {
				t.Error("rendered a value that lost a picture")
			}
		})
	}
}

func TestPictureImportsKeepLiteralAndAppDefinedTags(t *testing.T) {
	block := pictureBlock("second", "Market")
	app := Field{Atoms: []Atom{{Name: "picture", Block: true}}}
	got, err := app.Parse("<div>" + block + "</div>")
	if err != nil || got.Stored != "<p>Market</p>" {
		t.Fatalf("changed an app-defined atom to %q, %v", got.Stored, err)
	}
	field := pictureField()
	plain := template.HTMLEscapeString(block)
	got, err = field.Parse("<p>" + plain + "</p><template>" +
		block + "</template>")
	if err != nil || field.Text(got.Stored) != block {
		t.Fatalf("changed literal HTML to %q, %v", got.Stored, err)
	}
	field.Format = Markdown
	for _, literal := range []string{
		"`" + block + "`", "![" + block + "](cover.png)",
	} {
		got, err = field.Parse(literal)
		if err != nil || field.Text(got.Stored) != literal {
			t.Fatalf("changed literal Markdown to %q, %v", got.Stored, err)
		}
	}
}
