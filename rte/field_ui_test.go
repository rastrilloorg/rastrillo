//go:build browser

package rte

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestRTEFieldModuleUI holds rte-field.js, the entry module, to what ui's
// browser tests cannot reach through the real partial: a field the partial
// never draws (a placeholder, a format or feature name the script does not
// know, an atom nobody has registered yet), what a refused feature can and
// cannot put
// on the screen, and the renaming that keeps pasted styles out of the CSP's
// way. ui's rte_browser_test.go runs the partial itself, under the real CSP,
// through a form to the server.
func TestRTEFieldModuleUI(t *testing.T) {
	ctx := newRTEBrowser(t)
	ts := serveTestPage(t)
	page := &rtePage{t: t, ctx: ctx, mod: chromedp.ModifierCtrl}
	var mod string
	page.do("open field.html", chromedp.Navigate(ts.URL+"/testdata/field.html"),
		chromedp.WaitVisible(chromedp.CSS(`body[data-ready]`)),
		chromedp.Evaluate[chromedp.Void](watchSelection))
	page.eval(`window.__mod`, &mod)
	if mod == "meta" {
		page.mod = chromedp.ModifierMeta
	}

	t.Run("a field that mounts", func(t *testing.T) {
		var early int
		page.eval(`window.__mountedEarly`, &early)
		if early != 0 {
			t.Errorf("%d editors mounted before a later module ran; mounting "+
				"must wait for DOMContentLoaded", early)
		}
		ed := page.attrs("#ok-editor", "data-placeholder", "aria-labelledby")
		if attr(ed, "data-placeholder") != "Say something" {
			t.Errorf("the editor's placeholder is %s, want the textarea's",
				attr(ed, "data-placeholder"))
		}
		var name string
		page.eval(`document.getElementById(document.getElementById("ok-`+
			`editor").getAttribute("aria-labelledby")).textContent`, &name)
		if name != "Body" {
			t.Errorf("the editor is labelled %q, want its field's label", name)
		}
		if tb := page.attrs(`[data-rst-rte-toolbar="ok"]`, "hidden",
			"inert"); tb["hidden"] != nil || tb["inert"] != nil {
			t.Errorf("the mounted field's toolbar is still hidden=%s inert=%s",
				attr(tb, "hidden"), attr(tb, "inert"))
		}
	})

	t.Run("markup the script cannot read is left as it was",
		func(t *testing.T) {
			for _, id := range []string{"bad", "typo"} {
				attrs := page.attrs("#"+id, "hidden", "required",
					"data-rte-failed")
				if attrs["hidden"] != nil || attrs["data-rte-failed"] == nil {
					t.Errorf("#%s: hidden=%s data-rte-failed=%s, want the "+
						"plain textarea, marked failed", id, attr(attrs,
						"hidden"), attr(attrs, "data-rte-failed"))
				}
				if tb := page.attrs(`[data-rst-rte-toolbar="`+id+`"]`,
					"hidden"); tb["hidden"] == nil {
					t.Errorf("#%s: its toolbar is showing over a field with "+
						"no editor", id)
				}
				var editors int
				page.eval(`document.querySelectorAll("#`+id+`-editor").length`,
					&editors)
				if editors != 0 {
					t.Errorf("#%s: a half-built editor is left on the page", id)
				}
			}
			if attrs := page.attrs("#bad",
				"required"); attrs["required"] == nil {
				t.Error("#bad lost its required attribute")
			}
			if got := page.value("bad"); got != `{\rtf1 kept}` {
				t.Errorf("#bad's value changed to %q", got)
			}
			var errs []string
			page.eval(`window.__errors`, &errs)
			joined := strings.Join(errs, "\n")
			for _, want := range []string{`unknown format "rtf"`,
				`unknown feature "bolt"`} {
				if !strings.Contains(joined, want) {
					t.Errorf("no console error says %s; got:\n%s", want, joined)
				}
			}
		})

	// ghost declares an atom no module has registered. An editor without it
	// would read the atom as its words and the next save would store them in
	// its place, so the field waits as the textarea: not failed, since a
	// module registering the atom later must still get its editor.
	t.Run("a field waits for its atom", func(t *testing.T) {
		attrs := page.attrs("#ghost", "hidden", "data-rte-failed",
			"data-rte-waiting")
		if attrs["hidden"] != nil || attrs["data-rte-failed"] != nil ||
			attr(attrs, "data-rte-waiting") != "ghost" {
			t.Errorf("#ghost: hidden=%s data-rte-failed=%s "+
				"data-rte-waiting=%s, want a visible textarea waiting for "+
				"ghost",
				attr(attrs, "hidden"), attr(attrs, "data-rte-failed"),
				attr(attrs, "data-rte-waiting"))
		}
		var warnings, errs []string
		page.eval(`window.__warnings`, &warnings)
		page.eval(`window.__errors`, &errs)
		var ghost []string
		for _, warning := range warnings {
			if strings.Contains(warning, "#ghost") {
				ghost = append(ghost, warning)
			}
		}
		if count := len(ghost); count != 1 || !strings.Contains(ghost[0],
			"#ghost waits for atom ghost") {
			t.Errorf("want one warning naming the missing atom, got %q",
				warnings)
		}
		if strings.Contains(strings.Join(errs, "\n"), "ghost") {
			t.Errorf("waiting for an atom is reported as an error: %q", errs)
		}

		page.eval(`window.__registerAtom("ghost", {}), true`, new(bool))
		var editors int
		page.eval(`document.querySelectorAll("#ghost-editor").length`, &editors)
		if editors != 1 {
			t.Fatalf("registering ghost mounted %d editors, want 1", editors)
		}
		if attrs := page.attrs("#ghost",
			"data-rte-waiting"); attrs["data-rte-waiting"] != nil {
			t.Errorf("#ghost still says it waits: %s", attr(attrs,
				"data-rte-waiting"))
		}
		var atomsShown int
		page.eval(`document.querySelectorAll('#ghost-editor `+
			`[data-rst-atom="ghost"]').length`, &atomsShown)
		if got := page.value("ghost"); atomsShown != 1 ||
			got != `<p><span data-rst-atom="ghost">kept</span></p>` {
			t.Errorf("mounted late, the editor shows %d ghost atoms and "+
				"the field holds %q", atomsShown, got)
		}
	})

	// boom's atom draws itself with a node view that throws, so its mount
	// fails inside the editor's construction, after the script took the
	// field's value from data-rst-rte-value. The field must come back as
	// the partial drew it: the words in the textarea, and no editor mark, so
	// the form posts plain text, which the server reads as typed.
	t.Run("a mount that fails part-way leaves plain text and no mark",
		func(t *testing.T) {
			page.eval(`window.__registerAtom("boom", { nodeView: () => { `+
				`throw `+
				`new Error("boom view"); } }), true`, new(bool))
			attrs := page.attrs("#boom", "hidden", "data-rte-failed")
			if attrs["hidden"] != nil || attrs["data-rte-failed"] == nil {
				t.Errorf("#boom: hidden=%s data-rte-failed=%s, want the plain "+
					"textarea, marked failed", attr(attrs, "hidden"),
					attr(attrs, "data-rte-failed"))
			}
			var posted struct {
				Value string
				Marks int
			}
			page.eval(`(() => {
				const d = new FormData(document.getElementById("form"));
			    const inputs = document.querySelectorAll('[name="boom.rte"]');
                return {Value: d.get("boom"),
                    Marks: d.getAll("boom.rte").length + inputs.length};
            })()`, &posted)
			if posted.Value != "a < b w" || posted.Marks != 0 {
				t.Errorf("after the failed mount the form posts %q with %d "+
					"marks, want %q and none", posted.Value, posted.Marks,
					"a < b w")
			}
			var errs []string
			page.eval(`window.__errors`, &errs)
			if !strings.Contains(strings.Join(errs, "\n"), "boom view") {
				t.Errorf("the failed mount was not reported; errors:\n%s",
					strings.Join(errs, "\n"))
			}
		})

	t.Run("a refused mark cannot be drawn", func(t *testing.T) {
		// The Markdown field refuses bold: Mod-b does nothing, and a paste
		// in ProseMirror's own shape (read by the schema, not the codec)
		// keeps the words and drops the bold.
		page.click("#plain-editor")
		page.typeText("a")
		page.modKey("b", false)
		page.typeText("b")
		page.expectValue("typed with Mod-b", "plain", "ab")
		page.eval(`(() => {
			const dt = new DataTransfer();
			dt.setData("text/plain", "x");
			dt.setData("text/html",
				'<p data-pm-slice="1 1 []"><strong>x</strong></p>');
			const target = document.getElementById("plain-editor");
			target.dispatchEvent(new ClipboardEvent("paste", {
			    clipboardData: dt, bubbles: true, cancelable: true,
			}));
			return true;
		})()`, new(bool))
		page.expectValue("pasted bold", "plain", "abx")
		var strong int
		page.eval(`document.querySelectorAll("#plain-editor strong, `+
			`#plain-editor b").length`, &strong)
		if strong != 0 {
			t.Errorf("the field refuses bold and shows %d bold runs", strong)
		}
	})

	t.Run("quietStyles", func(t *testing.T) {
		for _, testCase := range []struct{ in, want string }{
			{`<span style="font-weight:700">x</span>`,
				`<span data-rte-style="font-weight:700">x</span>`},
			{`<SPAN STYLE='a'>x</SPAN>`, `<SPAN data-rte-style='a'>x</SPAN>`},
			{`<b style=bold>x</b>`, `<b data-rte-style=bold>x</b>`},
			{`<i title="a>b" style="c">x</i>`,
				`<i title="a>b" data-rte-style="c">x</i>`},
			{`<p class=x style = "c" id=y>`,
				`<p class=x data-rte-style = "c" id=y>`},
			{`<br/style="c">`, `<br/data-rte-style="c">`},
			{`<p data-style="c" styles="d">`, `<p data-style="c" styles="d">`},
			// Words and code are not tags.
			{`a < b style="c"`, `a < b style="c"`},
			{`<!-- <p style="c"> --><p style="d">`,
				`<!-- <p style="c"> --><p data-rte-style="d">`},
			{`<style>p{}</style><textarea><b style="c"></textarea><p ` +
				`style="d">`, `<style>p{}</style><textarea><b style="c">` +
				`</textarea><p data-rte-style="d">`},
			{`<SCRIPT>x("<p style=1>")</Script><p style=2>`,
				`<SCRIPT>x("<p style=1>")</Script><p data-rte-style=2>`},
			{`</p style="c">`, `</p style="c">`},
			// Cut short anywhere, nothing is lost.
			{`<p style="c`, `<p data-rte-style="c`},
			{`<p style`, `<p data-rte-style`},
			{`<p`, `<p`},
			{`<style>p{`, `<style>p{`},
			{``, ``},
		} {
			arg, _ := json.Marshal(testCase.in)
			var got string
			page.eval(`window.__quietStyles(`+string(arg)+`)`, &got)
			if got != testCase.want {
				t.Errorf("quietStyles(%q)\n got %q\nwant %q", testCase.in,
					got, testCase.want)
			}
		}
	})
}
