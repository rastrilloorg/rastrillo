package mark

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"testing"
)

func TestManifestAndSVGEscapeTheName(t *testing.T) {
	const name = `Tom & Jerry's "Café" and a long tail`
	files := drawn(t, name, day)

	var manifest struct {
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		ThemeColour     string `json:"theme_color"`
		BackgroundColor string `json:"background_color"`
		Display         string `json:"display"`
		Icons           []struct {
			Src, Sizes, Type string
		} `json:"icons"`
	}
	if err := json.Unmarshal(files[Manifest], &manifest); err != nil {
		t.Fatalf("manifest: %v\n%s", err, files[Manifest])
	}
	if manifest.Name != name {
		t.Errorf("name = %q, want %q", manifest.Name, name)
	}
	if want := `Tom & Jerry'`; manifest.ShortName != want {
		t.Errorf("short_name = %q, want %q", manifest.ShortName, want)
	}
	if manifest.Display != "browser" ||
		manifest.BackgroundColor != day.Background.Light ||
		manifest.ThemeColour != day.Background.Light {
		t.Errorf("manifest = %+v", manifest)
	}
	icons := manifest.Icons
	if len(icons) != 2 || icons[0].Src != Icon192 ||
		icons[0].Sizes != "192x192" || icons[1].Src != Icon512 ||
		icons[1].Sizes != "512x512" || icons[1].Type != "image/png" {
		t.Errorf("icons = %+v", icons)
	}

	decoder := xml.NewDecoder(bytes.NewReader(files[FaviconSVG]))
	for {
		_, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("favicon.svg: %v\n%s", err, files[FaviconSVG])
		}
	}
}
