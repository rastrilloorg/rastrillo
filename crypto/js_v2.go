package crypto

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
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

// jsDirectiveV2 is the directive a browser holds a script element to.
const jsDirectiveV2 = "script-src-elem"

// jsSourceV2 is the source that lets the twin run its fallback there:
// the hash of the embedded file. pq.mjs holds the same hash, and puts
// it on the script element it loads the file with.
func jsSourceV2() string {
	bundle, err := jsTwinV2.ReadFile("js/" + jsBundleV2)
	if err != nil {
		// The file is embedded, so reading it does not fail.
		panic(err)
	}
	sum := sha256.Sum256(bundle)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// JSV2CSPAllow returns allow with what the v2 twin's fallback needs of
// a page's Content-Security-Policy added, for rastrillo.Options.CSPAllow:
//
//	rastrillo.Serve(rastrillo.Options{
//		Mux:      mux,
//		CSPAllow: crypto.JSV2CSPAllow(nil),
//	})
//
// It adds the SHA-256 of the vendored file to script-src-elem and
// nothing else, changes nothing in allow itself, and takes nil for an
// app that allows nothing more. DefaultCSP then reads
//
//	default-src 'self'; …; script-src-elem 'self' 'sha256-…'
//
// Without it the twin's fallback is refused, and every call that needs
// it throws BackendUnavailable, which says so. What it allows is that
// one file, wherever it is loaded from. It does not allow blob:, so a
// page still runs no other script from a blob: address, such as one
// made from an attachment or from text. script-src-elem is the
// narrowest place for the source: a browser holds a script element to
// it, and falls back to script-src and then default-src only where a
// policy has none. An app that writes a script-src-elem of its own in
// Options.CSP gets the hash added to that one.
//
// Two kinds of app need more than this. A browser ignores
// 'unsafe-inline' in a directive that has a hash, so an app that relies
// on it for inline scripts has to allow those by their hashes. And a
// module worker has no script element to carry the hash, so a worker
// that uses the twin has to be served with a policy of its own that
// allows blob: in script-src-elem. The page's policy stays as it is.
func JSV2CSPAllow(allow map[string][]string) map[string][]string {
	added := maps.Clone(allow)
	if added == nil {
		added = map[string][]string{}
	}
	source := jsSourceV2()
	if !slices.Contains(added[jsDirectiveV2], source) {
		added[jsDirectiveV2] = append(
			slices.Clone(added[jsDirectiveV2]), source)
	}
	return added
}
