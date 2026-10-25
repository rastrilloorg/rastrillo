//go:build browser

package designsystem

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/harness"
)

// TestTheRichTextFieldIsEnhancedInItsPreview opens each rte-field
// preview as its frame does and waits for the editor to mount. The Go
// gates can see that a preview links rte-field.js as a module; only an
// engine can say the module ran: that its relative imports resolved
// under rte's one hashed directory (the tree's Tree handler fails the
// test on a file it does not have, and the harness on any console
// error), that the toolbar was revealed, and that each state's
// Editor reached the page, so the Markdown state offers no headings.
func TestTheRichTextFieldIsEnhancedInItsPreview(t *testing.T) {
	files := render(t)
	var srcs []string
	for _, pk := range componentPages() {
		for _, fd := range frameDocs(t, files, galleryPage(t, files, RootTheme(), "en", pk.Kind)) {
			if strings.Contains(fd.Doc, "data-rst-rte") {
				srcs = append(srcs, fd.Src)
			}
		}
	}
	// One preview per state in samples.go: Bare, then Markdown.
	if len(srcs) != 2 {
		t.Fatalf("found %d rte-field previews on the component pages, want 2 (Bare, Markdown)", len(srcs))
	}

	rig := harness.New(t, func(string) http.Handler { return treeHandler(t) })
	ctx, cancel := context.WithTimeout(rig.Context(), 60*time.Second)
	defer cancel()

	want := [][]string{
		{"bold", "italic", "link", "heading", "subheading", "insertUnorderedList", "insertOrderedList"},
		{"bold", "italic", "link", "insertUnorderedList", "insertOrderedList"},
	}
	for i, src := range srcs {
		where := src
		if err := chromedp.Run(ctx,
			chromedp.EmulateViewport(800, 600),
			chromedp.Navigate(rig.Origin+src),
		); err != nil {
			t.Fatalf("%s: loading: %v", where, err)
		}
		until(t, ctx, where+": the editor mounts", `!!document.querySelector(".rte-editor")`)
		var raw string
		if err := chromedp.Run(ctx, chromedp.Evaluate(`JSON.stringify({
		  toolbarHidden: document.querySelector("[data-rst-rte-toolbar]").hidden,
		  textareaShown: document.querySelector("textarea[data-rst-rte]").checkVisibility(),
		  cmds: [...document.querySelectorAll("[data-rst-rte-toolbar] button")].map(b => b.dataset.cmd),
		})`, &raw)); err != nil {
			t.Fatalf("%s: reading the field: %v", where, err)
		}
		var got struct {
			ToolbarHidden, TextareaShown bool
			Cmds                         []string
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%s: decoding %q: %v", where, raw, err)
		}
		if got.ToolbarHidden {
			t.Errorf("%s: the editor mounted and left its toolbar hidden", where)
		}
		if got.TextareaShown {
			t.Errorf("%s: the editor mounted and the textarea still shows beside it", where)
		}
		if !slices.Equal(got.Cmds, want[i]) {
			t.Errorf("%s: toolbar offers %q, want %q", where, got.Cmds, want[i])
		}
	}
}
