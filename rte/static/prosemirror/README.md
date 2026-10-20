# Vendored: ProseMirror

One ES module, `prosemirror.js`, bundling the ProseMirror packages the editor
uses and their three small dependencies. Every pin — package, version, npm SRI
integrity, and the esbuild version — lives in `manifest.txt`, which is the only
place a version is written.

**Why one bundle and not the packages' own files.** The published files import
each other by package name (`from "prosemirror-model"`). A browser resolves
those only through an import map on every page, and plain Node — where the
editor's document logic is tested — has no import maps at all. One
self-contained file imports cleanly in both. Recommended independently by two
reviews on 2026-09-13; see
Tito Go's `docs/superpowers/specs/2026-09-13-prosemirror-message-editor-design.md` §1.

**How it is built.** `rte/vendor-prosemirror.sh` downloads each
tarball from the npm registry, checks it against the manifest's integrity,
bundles `rte/build/prosemirror-entry.js` with
a pinned esbuild (run through `go tool` from a go.mod kept in the Go module
cache, so nothing is added to Rastrillo's `go.mod` or `package.json`, and
`go build` never runs it), and copies each
package's licence here as `LICENSE-<package>`. The output is unminified so a
diff of an upgrade can be read. The entry exports names one by one, so esbuild
drops what the editor does not use.

**Fences.** `TestVendoredProseMirrorMatchesItsManifest` (plain Go) checks the
bundle's header against the manifest, that no bare import survived, that
`prosemirror-model` is bundled exactly once, and that every licence is present.
CI runs it as the Makefile's `rte-vendor-check` target on every run, which
rebuilds from the manifest and fails if the committed files differ — the only check that proves
the bytes came from the pinned sources. It builds from a warm cache in the
runner's own module cache, so a normal run needs no network at all.

**To upgrade:** edit a line in `manifest.txt` (integrity from
`curl -s https://registry.npmjs.org/<name>/<version> | jq -r .dist.integrity`),
run `rte/vendor-prosemirror.sh`, run `go test ./rte`,
and commit the manifest, bundle and licences together.

**To use a new export:** add it to `rte/build/prosemirror-entry.js`
and re-run the script.

Licences: all MIT (`LICENSE-*` alongside).
