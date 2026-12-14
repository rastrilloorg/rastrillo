package crypto

import (
	"embed"
	"io/fs"
	"maps"
	"slices"
)

// jsBundleV2 is the vendored fallback's path inside JSV2. Its name
// carries its version, so a browser's cache tells one from the next.
const jsBundleV2 = "vendor/noble-pq-0.7.1.mjs"

//go:embed js/crypto-v2.mjs js/pq.mjs js/pq-kat.mjs
//go:embed js/vendor/noble-pq-0.7.1.mjs
var jsTwinV2 embed.FS

// JSV2 returns the JS twin of v2 as a file system of four ES modules,
// for an app to serve under one path:
//
//	crypto-v2.mjs               the API: sealV2, openV2, signV2, verifyV2
//	pq.mjs                      the choice of backend, and its self-test
//	pq-kat.mjs                  the known answers of that self-test
//	vendor/noble-pq-0.7.1.mjs   the fallback, fetched only when needed
//
// A page imports crypto-v2.mjs, and the others are found from it by
// relative path, so serve all four together, as they are here:
//
//	mux.Handle("GET /crypto/", http.StripPrefix("/crypto/",
//		http.FileServerFS(crypto.JSV2())))
//
// The twin uses the browser's own ML-KEM-1024 and ML-DSA-65 where it
// has them and they pass their known answers, and the vendored file
// where not. No build step is needed. `JS` returns the twin of v1 and
// the symmetric functions, which is another file.
//
// The twin does not import the vendored file from its address. It
// fetches the file, runs it only if its SHA-256 is the one pq.mjs
// holds, which a test here holds to the embedded file, and then runs
// those bytes from a blob: address. So the fallback that runs in a
// page is, byte for byte, the one this rastrillo was built with,
// whatever the server, a cache or the page's import map did with the
// file's own address. The page and the twin's other three files are
// trusted as they were served. A page's Content-Security-Policy has to
// let the bytes run: see JSV2CSPAllow.
func JSV2() fs.FS {
	twin, err := fs.Sub(jsTwinV2, "js")
	if err != nil {
		// Sub fails only for a path that is not valid, and "js" is.
		panic(err)
	}
	return twin
}

// jsDirectiveV2 is the directive a browser holds import() to, and
// jsSourceV2 the source that lets the twin run its fallback there: a
// module at a blob: address, which the twin makes from bytes it has
// held to their hash.
const (
	jsDirectiveV2 = "script-src-elem"
	jsSourceV2    = "blob:"
)

// JSV2CSPAllow returns allow with what the v2 twin's fallback needs of
// a page's Content-Security-Policy added, for rastrillo.Options.CSPAllow:
//
//	rastrillo.Serve(rastrillo.Options{
//		Mux:      mux,
//		CSPAllow: crypto.JSV2CSPAllow(nil),
//	})
//
// It adds blob: to script-src-elem and nothing else, changes nothing in
// allow itself, and takes nil for an app that allows nothing more.
// DefaultCSP then reads
//
//	default-src 'self'; …; script-src-elem 'self' blob:
//
// Without it the twin's fallback is refused, and every call that needs
// it throws BackendUnavailable, which says so. script-src-elem is the
// narrowest place for the source: a browser holds a script element and
// an import() to it, and falls back to script-src and then default-src
// only where a policy has none. blob: in script-src would allow the
// same, and a worker made from a blob: address besides, since
// worker-src falls back to script-src. An app that writes a
// script-src-elem of its own in Options.CSP gets blob: added to that
// one.
//
// What it allows is wider than the twin. With blob: there, the policy
// lets a page run every script at a blob: address, in a script element
// or an import(), and not only the one the twin makes. The twin holds
// the bytes of its own blob to a hash, and nothing holds any other. So
// the app's own scripts can run code they have built from text, which
// the policy otherwise refuses as it refuses eval. And an app that
// makes blob: addresses from what it was sent, an attachment or a
// download, has to keep them from anything that loads a script: the
// policy would have refused such an address before, and now runs it.
func JSV2CSPAllow(allow map[string][]string) map[string][]string {
	added := maps.Clone(allow)
	if added == nil {
		added = map[string][]string{}
	}
	if !slices.Contains(added[jsDirectiveV2], jsSourceV2) {
		added[jsDirectiveV2] = append(
			slices.Clone(added[jsDirectiveV2]), jsSourceV2)
	}
	return added
}
