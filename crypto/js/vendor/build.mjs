// build.mjs rebuilds noble-pq-0.7.1.mjs from its pinned inputs, so
// anybody can rebuild and compare the file every app serves
// (docs/superpowers/specs/2026-12-04-crypto-v2-design.md, section 5.3).
// Upstream ships no single file to vendor, so this is how ours is made.
//
//   node build.mjs check   rebuild, and compare with the checked-in
//                          file, byte for byte (make bundle; hub CI)
//   node build.mjs write   rebuild, and write the file (make bundle-write)
//
// It fetches each input from the npm registry by URL, refuses one whose
// npm integrity (SHA-512) or SHA-256 is not the one pinned below, and
// runs the pinned esbuild on entry.mjs. The registry can refuse to
// serve an input; it cannot substitute one. Fetched inputs are kept in
// NOBLE_BUNDLE_CACHE, by default .build/noble-bundle in the checkout.
//
// It needs Node 20 or later, tar, and the network for inputs not
// already cached. Raising a version means new pins here, a new output
// hash in RECORD.md, in the Go test and in pq.mjs, and the vectors
// again: RECORD.md says how.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync,
  rmSync, writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, "..", "..", "..");
const output = "noble-pq-0.7.1.mjs";
const npm = "https://registry.npmjs.org/";

// The bundle uses these three packages. @noble/post-quantum 0.7.1 pins
// the other two at exactly these versions. It also pins @noble/ciphers
// 2.4.0, which only its Falcon code imports. entry.mjs never reaches
// Falcon, so @noble/ciphers is not fetched.
const packages = [
  {
    name: "@noble/post-quantum", version: "0.7.1",
    url: npm + "@noble/post-quantum/-/post-quantum-0.7.1.tgz",
    integrity: "sha512-+P9981IiAnVh+rmcubozzVwrEy3XsN/tMhTnvsjV9VDaYpOnNCqWqKo2FLWxbu92YHfjGIlE5XnW175UK+ln+Q==",
    sha256: "e98947485ff33c322ce75f8ae32cf7041a510dca9b8135f10475c8c10c956bab",
  },
  {
    name: "@noble/curves", version: "2.4.0",
    url: npm + "@noble/curves/-/curves-2.4.0.tgz",
    integrity: "sha512-P4/62zrgfH33CneE3Dn4WhJVA22YUU0eR51wKIan4NVRvwsA0YnPTwWGpNbpuacSujmSFLvyzpyuR30+fbq2Ew==",
    sha256: "55279c71b0201d6c0e58d0206d15825359e02a3932f326ba7b7909ac2d334aa9",
  },
  {
    name: "@noble/hashes", version: "2.4.0",
    url: npm + "@noble/hashes/-/hashes-2.4.0.tgz",
    integrity: "sha512-X5XaVWZIBCT7HHZGm5I7ZQXDwLG+bGXuSrMQAW+7Zvl87h1kmc1ZB1VSRJcpUfoUrGQp4Fkoxm5kZ+Ms+aW+eA==",
    sha256: "e1946149b780017b2564fcc092cb01c04e1d7f20627d0296c17da8868f4436dc",
  },
];

// esbuild 0.28.2 ships one binary package for each platform, and the
// build runs that binary itself, not the esbuild package's wrapper
// around it. One is pinned for each platform the bundle may be built
// on: a Mac, and Linux on either processor. Hub CI's is ARM.
const bundlers = {
  "darwin-arm64": {
    name: "@esbuild/darwin-arm64", version: "0.28.2",
    url: npm + "@esbuild/darwin-arm64/-/darwin-arm64-0.28.2.tgz",
    integrity: "sha512-n4KqkOQrraxHJcgjM1RvwbigfQKIKJVpM7xp+KsxiyUSrRdIXnt73VhrPAx0fV44hgfmIVKjxMN9J1t5jySVkw==",
    sha256: "1980cde09749094452b20d36ff267585ccb3f72749c7bc97291cd9996ccf5a2a",
  },
  "linux-x64": {
    name: "@esbuild/linux-x64", version: "0.28.2",
    url: npm + "@esbuild/linux-x64/-/linux-x64-0.28.2.tgz",
    integrity: "sha512-4xTZr1FUmSoQW4XIWmit3tzQrUTZM+N3P0XV8xROKYF50XfI7xeO90+1bZvNwxIufQ9hDQVRJH5YhgPVF8A/HQ==",
    sha256: "9573bb2233aab0f9ea7647d5cca9726113cc1768de61d66b17267f4db84488f6",
  },
  "linux-arm64": {
    name: "@esbuild/linux-arm64", version: "0.28.2",
    url: npm + "@esbuild/linux-arm64/-/linux-arm64-0.28.2.tgz",
    integrity: "sha512-pW4AC0P3it8c7do9MVM4p51FzHzdM/TZrerurgRcHJ2WTa1VQ1CIq18xncfpBJw4ojkiZZrKW2yIBWBP92j6Ug==",
    sha256: "a96dbfa41d3ef5dbd1ef22b1c10d5187be9267e86093a870f06402a7ec931596",
  },
};

// The command RECORD.md records, with the banner and the output's name
// added where it runs. Not minified, so that the file can be read and
// compared with the packages; no source map; each package's own
// licence comments left where they are.
const esbuildArguments = [
  "entry.mjs", "--bundle", "--format=esm", "--platform=browser",
  "--target=es2022", "--legal-comments=inline", "--log-level=warning",
];

const count = (number) => number.toLocaleString("en-US");

function fail(message) {
  console.error("build.mjs: " + message);
  process.exit(1);
}

function digest(algorithm, bytes, encoding) {
  return createHash(algorithm).update(bytes).digest(encoding);
}

// `mismatch` reports how bytes differ from this pin, or returns an
// empty string.
function mismatch(pin, bytes) {
  const integrity = "sha512-" + digest("sha512", bytes, "base64");
  if (integrity !== pin.integrity) {
    return `has npm integrity ${integrity}, not the pinned ${pin.integrity}`;
  }
  const sha256 = digest("sha256", bytes, "hex");
  if (sha256 !== pin.sha256) {
    return `has SHA-256 ${sha256}, not the pinned ${pin.sha256}`;
  }
  return "";
}

// `fetched` returns the pinned tarball's bytes, from the cache or, if
// it is not there, from the network. A cached file is hashed again each time
// because the cache is only a cache. A download is written beside its
// place and renamed onto it, so a run that is stopped cannot leave a
// partial tarball at the path the cache is read from.
async function fetched(cache, pin) {
  const file = pin.name.replace("@", "").replace("/", "-") +
    "-" + pin.version + ".tgz";
  const path = join(cache, file);
  if (existsSync(path)) {
    const kept = readFileSync(path);
    if (mismatch(pin, kept) === "") return kept;
  }
  console.log("build.mjs: fetching " + pin.url);
  let response;
  try {
    response = await fetch(pin.url);
  } catch (error) {
    fail(`could not fetch ${pin.url} (${error.cause?.code ?? error.message}). ` +
      "The check did not get as far as the bundle: it needs the network " +
      `for whatever is not kept in ${cache}.`);
  }
  if (!response.ok) {
    fail(`${pin.url} answered ${response.status}`);
  }
  const bytes = Buffer.from(await response.arrayBuffer());
  const wrong = mismatch(pin, bytes);
  if (wrong !== "") {
    fail(`${pin.url} ${wrong}: not kept, and nothing is built from it`);
  }
  const partial = path + "." + process.pid + ".partial";
  writeFileSync(partial, bytes);
  renameSync(partial, path);
  return bytes;
}

// unpack puts an npm tarball's package directory at to. It is given the
// bytes that were hashed, never a path to read them from again: another
// process may write to the cache in between.
function unpack(tarball, to) {
  mkdirSync(to, { recursive: true });
  execFileSync("tar", ["-xzf", "-", "-C", to, "--strip-components=1"],
    { input: tarball });
}

// `licensed` stops the build unless the banner contains every line of
// the package's own LICENSE. @noble/hashes' built files carry no
// licence comment for the bundler to keep, so its notice travels in the
// banner. A new version with another licence must not slip by.
function licensed(banner, name, directory) {
  const has = new Set(banner.split("\n").map((line) => line.slice(3)));
  for (const line of readFileSync(join(directory, "LICENSE"), "utf8")
    .split("\n")) {
    if (line.trim() !== "" && !has.has(line)) {
      fail(`banner.txt does not hold this line of ${name}'s LICENSE: ${line}`);
    }
  }
}

async function build(cache, scratch) {
  const platform = process.platform + "-" + process.arch;
  const bundler = bundlers[platform];
  if (bundler === undefined) {
    fail(`no esbuild is pinned for ${platform}: add its package to ` +
      "bundlers, and its hashes to RECORD.md");
  }
  const banner = readFileSync(join(here, "banner.txt"), "utf8").trimEnd();
  for (const pin of packages) {
    const to = join(scratch, "node_modules", ...pin.name.split("/"));
    unpack(await fetched(cache, pin), to);
    licensed(banner, pin.name, to);
  }
  unpack(await fetched(cache, bundler), join(scratch, "esbuild"));
  cpSync(join(here, "entry.mjs"), join(scratch, "entry.mjs"));
  // esbuild runs from the scratch directory with relative paths only.
  // The paths it writes into the bundle's comments are therefore the
  // same wherever the build runs.
  execFileSync(join(scratch, "esbuild", "bin", "esbuild"), [
    ...esbuildArguments, "--banner:js=" + banner, "--outfile=" + output,
    "--metafile=meta.json",
  ], { cwd: scratch, stdio: "inherit" });
  return {
    built: readFileSync(join(scratch, output)),
    shares: shares(JSON.parse(readFileSync(join(scratch, "meta.json")))),
  };
}

// `shares` counts how many bundle bytes came from each package, using
// the bundler's own report. `RECORD.md` reports these source sizes in
// its table.
function shares(meta) {
  const bytes = new Map(packages.map((pin) => [pin.name, 0]));
  for (const [path, input] of Object.entries(meta.outputs[output].inputs)) {
    const name = path.split("/").slice(1, 3).join("/");
    if (bytes.has(name)) {
      bytes.set(name, bytes.get(name) + input.bytesInOutput);
    } else if (path !== "entry.mjs") {
      fail(`the bundle holds ${path}, which is from no pinned package`);
    }
  }
  return bytes;
}

// `contained` is a tripwire, and no more. These libraries compute, and
// the only page API they use is `crypto.getRandomValues`. It stops a
// rebuild whose output names one of the ordinary ways for code to reach
// beyond itself, so that a version which grows one is read before it is
// vendored.
//
// It looks for each name as a whole word anywhere in the file, in
// comments and strings too, so globalThis["fetch"] stops it as fetch(
// does. It cannot see a name that is put together as the code runs, or
// one it does not list. Passing the check proves nothing about the
// file: it confines no code. Whoever raises a version must still read
// what changed (RECORD.md, "Raising a version").
const reaches = [
  // the network
  "fetch", "XMLHttpRequest", "WebSocket", "WebTransport", "EventSource",
  "sendBeacon", "RTCPeerConnection",
  // other code
  "import", "importScripts", "require", "eval", "Function", "Worker",
  "SharedWorker", "Worklet", "WebAssembly", "setTimeout", "setInterval",
  // the page, and what it keeps
  "document", "navigator", "location", "localStorage", "sessionStorage",
  "indexedDB", "caches", "cookie", "postMessage", "BroadcastChannel",
  "MessageChannel",
  // other names for the global object: globalThis has its rule below
  "self", "global", "frames",
];

// The one use the bundle has for globalThis: finding getRandomValues.
const knownGlobal =
  'typeof globalThis === "object" ? globalThis.crypto : null';

// The Function constructor, come at through a constructor property.
const throughConstructor =
  /constructor\s*\.\s*constructor|constructor\s*\(\s*["'`]|\[\s*["'`]constructor["'`]\s*\]/;

function contained(built) {
  const text = built.toString("utf8");
  for (const reach of reaches) {
    if (new RegExp("\\b" + reach + "\\b").test(text)) {
      fail(`the bundle has "${reach}" in it, and is meant only to compute`);
    }
  }
  if (text.split(knownGlobal).join("").includes("globalThis")) {
    fail("the bundle uses globalThis for more than finding " +
      "crypto.getRandomValues, and is meant only to compute");
  }
  if (throughConstructor.test(text)) {
    fail("the bundle reaches a constructor through a constructor, and " +
      "is meant only to compute");
  }
}

// recorded stops the build unless RECORD.md has every hash the build
// rests on and every size it reports, so the record cannot fall behind
// the pins or the bundle. It stops as well unless pq.mjs carries the
// bundle's hash, which is what a page holds the file to before it runs
// it: a twin that is behind would run no fallback anywhere.
function recorded(built, shares) {
  const record = readFileSync(join(here, "RECORD.md"), "utf8");
  const hash = digest("sha256", built, "hex");
  const twin = readFileSync(join(here, "..", "pq.mjs"), "utf8");
  if (!twin.includes(`export const NOBLE_SHA256 =\n  "${hash}";`)) {
    fail(`pq.mjs does not hold the bundle to its SHA-256, ${hash}, as ` +
      "NOBLE_SHA256: it is behind this build");
  }
  const wanted = [hash, count(built.length) + " bytes"];
  for (const pin of [...packages, ...Object.values(bundlers)]) {
    wanted.push(pin.integrity, pin.sha256);
  }
  for (const bytes of shares.values()) {
    wanted.push("| " + count(bytes) + " |");
  }
  for (const fact of wanted) {
    if (!record.includes(fact)) {
      fail(`RECORD.md does not have "${fact}": it is behind this build`);
    }
  }
}

const mode = process.argv[2];
if (process.argv.length !== 3 || (mode !== "check" && mode !== "write")) {
  console.error("usage: node build.mjs check | write");
  process.exit(2);
}
const cache = process.env.NOBLE_BUNDLE_CACHE ||
  join(root, ".build", "noble-bundle");
mkdirSync(cache, { recursive: true });
const scratch = mkdtempSync(join(process.env.TMPDIR || tmpdir(),
  "noble-bundle."));
// No matter how the build ends, `fail()` exits from wherever it is, and
// an exit runs no `finally`.
process.on("exit", () => rmSync(scratch, { recursive: true, force: true }));
{
  const { built, shares } = await build(cache, scratch);
  contained(built);
  const hash = digest("sha256", built, "hex");
  const committed = join(here, output);
  if (mode === "write") {
    writeFileSync(committed, built);
    console.log(`build.mjs: wrote ${output}, ${count(built.length)} ` +
      `bytes, SHA-256 ${hash}`);
    for (const [name, bytes] of shares) {
      console.log(`build.mjs:   ${count(bytes)} bytes of it from ${name}`);
    }
  } else if (!existsSync(committed) ||
    !readFileSync(committed).equals(built)) {
    fail(`${output} does not match the pinned build: the inputs ` +
      `produce ${built.length} bytes with SHA-256 ${hash}. If the pins ` +
      "or entry.mjs changed on purpose, run make bundle-write and put " +
      "the new hash in RECORD.md, in crypto/js_v2_test.go and in " +
      "pq.mjs. Never edit the file by hand.");
  } else {
    recorded(built, shares);
    console.log(`build.mjs: ${output} is byte for byte what the pinned ` +
      `inputs build, ${count(built.length)} bytes, SHA-256 ${hash}`);
  }
}
