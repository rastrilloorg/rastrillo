package rastrillo

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// A hibernate route's activator starts replicating the DB path from the
// moment the instance boots (see OpenDB's comment) — so a zero-migration
// app must still leave a file on disk for it to stream, not just an
// in-memory sql.DB handle that never touched the driver.
func TestOpenDBCreatesFileWithNoMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")

	db, err := OpenDB(path, nil)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer db.Close()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected %s to exist after OpenDB, got: %v", path, err)
	}
}

// A second OpenDB against the same path (the activator's restore/wake
// cycle re-execs the binary against an already-replicated file) must
// still succeed — Ping against an existing, already-migrated database is
// not itself destructive or failure-prone.
func TestOpenDBIdempotentAgainstExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")

	db1, err := OpenDB(path, nil)
	if err != nil {
		t.Fatalf("first OpenDB: %v", err)
	}
	db1.Close()

	db2, err := OpenDB(path, nil)
	if err != nil {
		t.Fatalf("second OpenDB against existing file: %v", err)
	}
	defer db2.Close()
}

// TestBaseCatalogLayersUnderAppCatalog proves buildHandler actually
// threads Options.BaseCatalog into NewLocales' base argument (it used
// to be hardcoded nil) — not just that Locales.T itself layers
// correctly, which locale_test.go already covers. A generated
// gen/locales/locales.go var BaseCatalog is what an app wires here
// (design doc §9's manifest system); the app's own catalog must still
// win when both declare the same key, and a base-only key must still
// surface when the app catalog is silent on it.
func TestBaseCatalogLayersUnderAppCatalog(t *testing.T) {
	fsys := fstest.MapFS{
		"locales/en.toml": {Data: []byte("resource.notes.name = \"My Notes\"\n")},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(T(r, "resource.notes.name") + "|" + T(r, "ui.save")))
	})

	handler, err := buildHandler(Options{
		Mux:         mux,
		Locales:     []string{"en"},
		LocaleFS:    fsys,
		BaseCatalog: Catalog{"resource.notes.name": "Notes", "ui.save": "Save"},
	})
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))

	want := "My Notes|Save"
	if got := rec.Body.String(); got != want {
		t.Errorf("body = %q, want %q (app catalog must win over the base; a base-only key must still surface)", got, want)
	}
}

// Spec §12 item 9: boot refuses every CheckConfig failure, and accepts
// an app with no manifest or with only DefaultLocale. This binary links
// only the en pack (packs_test.go), so "de" is refused the way it would
// be in an app that forgot the import.
func TestHandlerRefusesEveryCheckConfigFailure(t *testing.T) {
	for name, opts := range map[string]Options{
		"no pack for the default": {DefaultLocale: "de"},
		"default not offered":     {DefaultLocale: "es", Locales: []string{"en"}},
		"non-canonical identity":  {Locales: []string{"en", "pt-pt"}},
		"duplicate":               {Locales: []string{"en", "en"}},
		"malformed":               {Locales: []string{"en", "de--CH"}},
	} {
		opts.Mux = http.NewServeMux()
		if _, closeFn, err := Handler(opts); err == nil {
			closeFn()
			t.Errorf("%s: Handler accepted %+v", name, opts)
		} else if !strings.Contains(err.Error(), "refusing to start") {
			t.Errorf("%s: %v does not say it refused to start", name, err)
		}
	}
	for name, opts := range map[string]Options{
		"no manifest, nothing set": {},
		"DefaultLocale only":       {DefaultLocale: "en"},
	} {
		opts.Mux = http.NewServeMux()
		_, closeFn, err := Handler(opts)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		closeFn()
	}
}

// The check runs before the database opens: a refused configuration
// must leave no file behind, or a misconfigured deploy would already
// have created (and, with migrations, changed) the database it refuses
// to serve.
func TestHandlerRefusesBeforeOpeningTheDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	if _, _, err := Handler(Options{DefaultLocale: "de", DBPath: path, Mux: http.NewServeMux()}); err == nil {
		t.Fatal("Handler accepted a default whose pack is not linked")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused configuration touched %s: %v", path, err)
	}
}

// Under SQLite's default, synchronous=FULL, every commit waits for an
// fsync of the WAL, and on an EBS volume that capped the TodoMVC
// bakeoff at 297 toggles a second (#234). NORMAL is still crash-safe
// in WAL mode: a power loss can drop the last commits, never corrupt.
func TestOpenDBOpensAtSynchronousNormal(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer db.Close()
	var level int
	if err := db.QueryRow("PRAGMA synchronous").Scan(&level); err != nil {
		t.Fatal(err)
	}
	if level != 1 {
		t.Fatalf("synchronous = %d, want 1 (NORMAL)", level)
	}
}

// DurableCommits reaches the database Serve opens, so an app on DBPath
// can ask for FULL without opening its own handle (#261).
func TestDurableCommitsOpensAtSynchronousFull(t *testing.T) {
	var level int
	_, closeDB, err := Handler(Options{
		DBPath:         filepath.Join(t.TempDir(), "app.db"),
		DurableCommits: true,
		Router: func(db *sql.DB) (*http.ServeMux, error) {
			err := db.QueryRow("PRAGMA synchronous").Scan(&level)
			return http.NewServeMux(), err
		},
	})
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	defer closeDB()
	if level != 2 {
		t.Fatalf("synchronous = %d, want 2 (FULL)", level)
	}
}

func TestAPanicAnswersAJSONClientInJSON(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	handler := recoverPanics(nil, logger, http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { panic("secret") }))
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Accept", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	var body struct {
		Status int
		Ref    string
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %q", recorder.Body)
	}
	if recorder.Code != 500 || body.Status != 500 || len(body.Ref) != 6 {
		t.Errorf("got %d %+v, want 500 with a six-character ref",
			recorder.Code, body)
	}
	if !strings.Contains(logged.String(), "ref="+body.Ref) {
		t.Errorf("log lacks ref %q: %s", body.Ref, &logged)
	}
	if strings.Contains(recorder.Body.String(), "secret") {
		t.Error("the response holds the panic's text")
	}
}

// panicThroughErrorPage answers a panic for a client sending accept, in
// an app whose ErrorPage writes "page" and the ref.
func panicThroughErrorPage(accept string) (body, logged string) {
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	errorPage := func(
		response http.ResponseWriter, _ *http.Request, status int, ref string,
	) {
		response.WriteHeader(status)
		response.Write([]byte("page ref=" + ref))
	}
	handler := recoverPanics(errorPage, logger, http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { panic("secret") }))
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Accept", accept)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Body.String(), log.String()
}

func TestAPanicStillDrawsTheAppsErrorPage(t *testing.T) {
	body, logged := panicThroughErrorPage("text/html,*/*;q=0.8")
	ref, drawn := strings.CutPrefix(body, "page ")
	if !drawn || len(ref) != len("ref=")+6 {
		t.Fatalf("body = %q, want the app's page with a ref", body)
	}
	if !strings.Contains(logged, ref) {
		t.Errorf("log lacks %q: %s", ref, logged)
	}
}

func TestAPanicSkipsTheErrorPageForAJSONClient(t *testing.T) {
	body, _ := panicThroughErrorPage("application/json")
	if !strings.HasPrefix(body, `{"status":500,"ref":"`) {
		t.Errorf("body = %q, want JSON and not the app's page", body)
	}
}
