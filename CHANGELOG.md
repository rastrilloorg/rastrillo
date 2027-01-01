# Changelog

Notable changes to rastrillo, newest first. Anything that can damage an app's
files or silently change its behaviour is called out first in its release,
whether or not it is the largest change.

This file starts at v0.23.0. Earlier releases are in the git history and their
tags; nothing has been reconstructed for them, because a changelog written
backwards from commits is a guess wearing a date.

## v0.70.0

**Fixed (security): asking to sign in with a passkey no longer adds a row to the database each time.** Severity: medium. Anyone could send `POST /passkey/discover/begin` over and over, and each request added a row. Now the first request stores one key for the app, and after that a row is added only when a registered passkey has signed.

- Upgrading adds two tables, `passkey_discover_key` and `passkey_discover_spent`. Someone who started signing in with a passkey just before you deploy has to start again. Adding a passkey, or using one as a second step, carries on as normal.
- If the database fails while the app looks up a passkey, the answer is now a 500. It was a 400 before, and `Config.Refused` was called as if the passkey were unknown. If the person leaves during the lookup, it now stops with a 503.

**Fixed (security): a session that has ended can't sign out the browser that changed the password.** Severity: low. It could when that browser's session was a copy made with `MintFor`, as `vault` makes. `RevokeOthers` now ends that link. If the password was changed before you upgraded, that link can last until the browser's session ends.

**These two fixes make a security review due.** If your app's last full review was on an earlier version, `rastrillo security` now says so, and `rastrillo security --strict` exits 1 until you record a new one. An app that uses `replace` for Rastrillo in its `go.mod` isn't told. [Security fixes in v0.70.0](https://github.com/rastrilloorg/rastrillo/blob/v0.70.0/docs/security-reviews/2027-01-v0.70.0.md) says which apps each fix affects.

**Changed: a transaction begun with `Transaction`, `Begin` or `BeginTx` takes the database's write lock when it begins.** A transaction that read first and then wrote failed at once with "database is locked" if another process, such as Litestream, was writing at that moment. The 5-second wait did not apply. Now it waits. This holds for `db.Open`, `rastrillo.OpenDB`, apps that use `Serve`, and `dbtest`.

- You do not need to change your app. If a transaction started with `Transaction`, `Begin` or `BeginTx` takes the lock itself, with a first statement that writes nothing, you can remove that statement.
- A transaction your app starts by running `BEGIN` as SQL is not changed. Write `BEGIN IMMEDIATE` there, or keep the statement that takes the lock.
- If another process holds the lock for more than 5 seconds, the error now comes when the transaction begins, not at its first write.
- A transaction that only reads now takes the lock too, and can wait for another process. [Transactions](/docs/reference/db#transactions) shows how to run it without the lock. Reads outside a transaction have not changed.
- To keep the old behaviour, open the database with the path `file:app.db?_txlock=deferred`.

**Added: `migrate`, `sessions`, `ratelimit` and `outbox` now work on MySQL and Postgres.** Use one of these if your data is already there, or if several copies of your app must share one database. SQLite is still the default, and the right choice for a new app. An app on SQLite doesn't need to change. [MySQL and Postgres](/docs/reference/dialect) shows how to open the database and write migrations for it.

- You need MySQL 8.0.17 or later, or Postgres 15 or later. MariaDB doesn't work.
- Other packages with tables don't work there yet. If your app uses one, `migrate.Apply` refuses to start and names it.
- `rastrillo new` and `rastrillo migration` still work only with SQLite.
- If your app opens MySQL or Postgres before it calls `rastrillo.Serve`, `rastrillo generate` warns that it can't compile your templates, and `rastrillo generate --check` fails while there are `rastrillo_templates_gen.go` files. Delete those files, and your pages render through `html/template`, which is slower. If another program in the module uses them, pass `--templates=false` instead.
- Rastrillo's tables there start with `rastrillo_`. Don't use that prefix for your own.
- Two requests can read the same old value before either writes. Use `Exclusive` when your app reads, decides and then writes.

**Fixed: two copies of a `migrate.Set` could overwrite each other's migrations.** Adding a migration to one could replace one you had added to the other.

**Fixed: a request that ended just as `ratelimit` began a transaction could hold up later writes.** The transaction stayed open. Now it always ends. The limit on wrong passphrases in `signin` had the same problem.

**Fixed: new apps close the database when they stop with an error.** The `main.go` that `rastrillo new` writes called `os.Exit` on errors, which skipped `database.Close()`. A request still running after the 10-second shutdown wait causes such an error. The app also ignored an error from `Close`. Now `main` closes the database before it exits, and reports a close that failed.

- `rastrillo new` does not change apps you already have. If yours must run anything after the database closes, such as a last copy to a bucket, change its `main.go` as [App shape](/docs/app-shape) shows.
- `rastrillo new` now refuses the names `build`, `errors` and `fmt`, because the new `main.go` uses them.

**Added: how to run Litestream inside your app.** Use it on a host that runs one process and cannot run a separate service. [Hosting elsewhere](/docs/hosting-elsewhere#litestream-inside-your-app) has the code, which `make ci` tests.

## v0.69.0

**Added: a search for a postal address.** `field-address` puts a search box above a form's address boxes. A person types part of an address and chooses one, and the boxes fill in. Package `addresses` asks the address provider from your server, so there is no outside script on the page. [Addresses](/docs/forms#addresses) shows how to use it.

- `static/` has two new files, `address.css` and `address.js`. An app made before this release gets them from `rastrillo doctor -fix`. Until then the search doesn't show, and the boxes work.
- A page loads them only when it shows the field. A live page loads every component script, so it now loads `address.js` too: 7 kB gzipped.
- Saving is stopped while a chosen address is on its way, so the old one can't be saved by mistake.

## v0.68.0

**New: `view.RequireForm` stops a handler from saving a form that did not arrive whole.** Since v0.66.0, reading a form fails when the client sends nothing for about 20 seconds, or when the person's session ends while the form arrives. `r.FormValue` and `r.PostFormValue` do not report that, so your handler gets blank fields and can save them. If your handlers use either method, put `view.RequireForm` on each route that takes a form. Rastrillo does not add it for you:

```go
r.With(view.RequireForm(1 << 20)).Post("/notes", createNote)
```

- Actions that call `visit.ReadForm`, and the pages that `rastrillo generate` writes, do not need it. Nor do Rastrillo's own sign-in pages.
- It holds the whole form in memory, up to the limit you give, and answers a body that is not a form with a 400. Leave it off a route that also takes JSON, or that streams an upload.

**Fixed: `form.Parse` refuses a form that did not arrive whole.** It read the missing fields as blank, so with no required field `OK` was true and your handler could save the blanks. Now `OK` is false, and `Errors` has `Bad request.` under `""`. A malformed form is refused the same way.

**Fixed: a form that broke off while middleware was reading it is refused.** `visit.ReadForm`, `visit.ReadBody` and `view.ReadForm` took what the middleware had read for the whole form.

**Changed: `view.ReadForm` reads multipart forms too.** Before, every field of one read as blank.

**Changed: Rastrillo uses chi v5.5.0.** Your app gets it when you upgrade. Check these if your app uses them:

- `middleware.ClientIPFromXFF` with no arguments now stops your app when it starts. Pass your proxy's address ranges.
- `middleware.ClientIPFromXFF` with address ranges now ignores `X-Forwarded-For` from a client outside them, and uses that client's own address.
- `middleware.Sunset` no longer sends the `Deprecation` header. To send it, add `middleware.Deprecation`, which writes the date in a new format. With a zero date, your app now stops when it starts. A date in another time zone is now converted to UTC.
- Mounting a router onto itself, or onto one it was made from with `With` or `Group`, now stops your app when it starts.
- `middleware.Maybe` now builds the middleware you give it once, not on every request. If that middleware keeps anything between requests, it is now shared.
- `middleware.ContentCharset` now lets a request without a body through, and accepts a charset in quotes.
- `middleware.SupressNotFound` no longer changes the request's own route while it looks for a match. Check your routes if you use it with mounted routers.

**Changed: Rastrillo uses version 1.9.1 of the MCP Go SDK.** The JSON your tools return stays the same.

- If your Go code or tests use the SDK's client, numbers in `StructuredContent` are now `json.Number`, not `float64`.
- That client no longer follows a redirect to another origin or HTTP method, apart from HTTP to HTTPS on the same host. Give it the final address.
- If a tool's input schema uses `x-mcp-header`, check that your app still starts. The SDK now refuses it in more places, such as inside `items` or `$defs`.
- A request that repeats the `Mcp-Protocol-Version` header now gets a 400. From protocol version 2026-07-28, so does one that repeats `Mcp-Method`, `Mcp-Name` or an `Mcp-Param-` header.

## v0.67.0

**Changed: Rastrillo uses Fiesta 2.7.0.** An existing app gets these changes when it upgrades and runs `rastrillo doctor -fix`.

- On a phone, the back link returns to your last visit to the page above, even if you opened other pages in between. Before, it could open a second copy of that page.
- Headings, stat labels and paragraphs are much less likely to leave one word alone on their last line, so some text wraps in a different place. If you compare screenshots in your tests, expect differences.
- In a stat band marked `pairs`, an odd stat at the end fills its line on a phone, unless the band has a hidden stat.
- A menu can now open another menu on a phone. Add `rst-shell-level` to say how deep a page is, and use `<nav rst-shell-rows>` for a menu inside a page. Pages without a level slide as they did before.

## v0.66.0

### Security advisory

v0.66.0 fixes three findings of medium severity and ten that are low. We found them while testing Rastrillo against its new spec and reviewing versions in other languages.

- **Affected:** `amadan.net/rastrillo/rastrillo` v0.65.0 and earlier.
- **Fixed in:** v0.66.0. Upgrade with the steps that follow.
- **Medium:** clients that stop sending or reading, or that open many connections, could keep an app from answering.
- **Medium:** password guesses sent at the same time could pass the limit on wrong ones.
- **Medium:** many password sign-ins at once could use up the memory of a small server.

See the full list and what each finding means for your app: [docs/security-reviews/2026-12-v0.66.0.md](https://github.com/rastrilloorg/rastrillo/blob/v0.66.0/docs/security-reviews/2026-12-v0.66.0.md).

### Upgrading and what changed

1. `go get amadan.net/rastrillo/rastrillo@v0.66.0`, then `go mod tidy`. Install the `rastrillo` command at the same version.
2. Run `rastrillo generate`. Until then, `rastrillo generate --check` fails.
3. If your app is behind a proxy, or has more than 1,000 live pages open at once, check `Options.MaxConnections`.
4. If a backup or another program reads the database as a different user, see [the new file mode](https://rastrillo.org/docs/hosting-elsewhere#a-plain-server).
5. Read the entries below that start with **Changed**. They can need a change in your code or your tests.

**Changed: `Serve` ends stalled requests and responses after about 20 seconds.** If no part of a request body arrives for about 20 seconds, `Serve` ends the request. If the client does not read any part of the response for that long, `Serve` ends the response. Before, either could stay open for as long as the client liked. A request whose body keeps arriving still has no time limit, and neither has a handler at work, an event stream or a WebSocket.

- If your app takes uploads, a client that pauses for longer gets an error and has to send the upload again. In your handler, reading the body then returns a timeout error.
- If a handler sets a read or write deadline with `http.ResponseController`, reading the body or writing the response still fails when it passes. A longer one does not keep a stalled request open.
- If a handler hijacks a connection, `Hijack` no longer returns a `*net.TCPConn` or `*net.UnixConn`. Reading, writing, deadlines, `CloseRead`, `CloseWrite` and `SyscallConn` work as before. Change code that asserts the type.

**Changed: an app has a limit on open connections.** `Serve` allows 4,096 at once, or twice your live hub's `MaxStreams` when that is more. Set the new `Options.MaxConnections` to replace that number. It is never more than seven eighths of the open file limit. Before, an app with too many connections stopped answering, `/healthz` included. Now it closes the connection that has been idle longest. If none is idle, it closes the connection whose request has been arriving longest. A handler is at work until it waits for more of the body, unless it has begun to answer. `Serve` never closes a connection whose handler is at work.

- At most seven eighths of the connections can have a request at work. If another request arrives, `Serve` can close a connection whose request body is still arriving to make room. If there is none, the new request gets a 503 with `Retry-After` and "This app is busy. Try again in a moment.", or `{"status":503}` for a JSON client. `/healthz` and `/api/version` are answered even when the app is busy.
- An open live stream is a request at work. If you raised `live.Config.MaxStreams`, check that the hub is in `Options.Live`, so that the limit follows. If not, set `Options.MaxConnections` to at least twice `MaxStreams`.
- If a proxy opens more than 4,096 connections to your app, set `Options.MaxConnections` higher than that number.
- If a handler hijacks connections and never closes them, your app used to run out of files, and your host restarted it. Now `/healthz` still answers while other requests get a 503. Close these connections, or point your host's check at a route of your own.
- Tests that use `rastrillo.Handler` have none of these limits, because it has no connections of its own.

**Fixed: guesses sent at the same time are counted.** The password sign-in and sign-up counted a wrong guess after checking it, so many guesses sent at once were all checked. Each attempt now counts before the password is checked, and stops counting if it does not fail. So an address gets at most ten checks in fifteen minutes, even when the attempts arrive at the same time. `totp.Handlers.Confirm`, which turns on an authenticator app, does the same.

- Sign-ups for one address sent at the same moment can now get a 429 where they got a 422. Nothing changes for a person who tries one password at a time.

**Changed: at most two passwords are hashed at a time.** A new hash takes 19 MiB of memory, and checking a password takes what its stored hash asks for. Before, there was no limit on how many ran at once. Now two run and the others wait until one is done. The limit is per process and covers sign-in, sign-up and the ready-made passphrase pages.

- `password.Hash` and `password.Verify` still work, and now wait too. In a handler, call the new `password.HashContext` and `password.VerifyContext` with `r.Context()`: they stop waiting when the client leaves. An error from `VerifyContext` means the password was not checked, so do not count it as a wrong one.
- If a job hashes many passwords, sign-ins wait behind it. Run it when few people sign in.
- When a client leaves before its password is checked, the guess is given back and nothing is logged.

**Fixed: a session that ends while a form is still arriving is refused.** Rastrillo looked a session up when the headers arrived, and your action wrote when the body had. Someone who signed out in between could still save. The session is now looked up again at the end of the body. If it has ended, nothing is written. `visit.ReadBody`, `visit.ReadForm`, generated actions, and the token, passkey and authenticator pages answer 403 "signed out". The ready-made sign-in pages redirect the person to sign in.

- Read the body before you begin a transaction, or give the store a `sessions.Config.Reader`. Without one it looks the session up through `Config.DB`, and `db.Open`'s writer has one connection, which your transaction holds.
- If the database does not answer this second lookup within 3 seconds, the person gets a 500 with "Something went wrong. Please try again." The log says why.
- `r.ParseForm` returns the new `sessions.ErrEnded` in this case, `sessions.Current` and `auth.From` find nobody, and `form.Parse` is not `OK`. A handler that checks one of these needs no change.
- If a handler of yours reads JSON or calls `r.ParseMultipartForm`, call the new `sessions.StillSignedIn(r)` after it and before you write. These readers can stop before the end of the body. Answer `sessions.ErrEnded` with 403 and any other error with 500.
- If your own middleware looks a session up with `sess.From` and passes it on, use the store's new method, `sess.WithSession(r, session)`, in place of `sessions.WithSession`.
- Run `go tool rastrillo generate` after you upgrade. Generated actions now call the new `view.ReadForm`, and `rastrillo generate --check` fails until you do. Until then, an action that reads a URL-encoded form also writes nothing for an ended session, but answers 400.
- A signed-in request with a body makes one more small read of the `sessions` table.
- The API token page now answers "Bad request." for a form it cannot read, where it said "bad form", and takes at most 1 MiB.

**Fixed: replacing a passphrase signs the person out everywhere else.** On the ready-made sign-in pages, a person's other sessions went on after they set a new passphrase, so someone who knew the old one stayed signed in. Those sessions now end. The browser that made the change stays signed in, and a first passphrase signs nobody out.

- If your app has its own page to change a password, call `sess.RevokeOthers(r, subject)` after you store the new hash. `docs/site/passwords.md` shows how.
- If your sessions are signed cookies, the other sessions do not end. To sign the person out everywhere, change the number your `Signed.Epoch` returns for them.

**Changed: pages for signed-in people are not stored by the browser.** Your app now sends `Cache-Control: no-store` when the request has a session cookie or the response sets a cookie. Before, the browser could keep a page and show it after the person signed out. This covers your error pages too.

- Your own `Cache-Control` wins, wherever you set it. Files from `Assets.Handler` and live updates keep theirs.
- If you serve files with `http.FileServer`, or pages with only an `ETag`, a signed-in person's browser now downloads them every time. Set a `Cache-Control` for them, such as `private, no-cache`. To send none, set `w.Header()["Cache-Control"] = nil`.
- When a signed-in person presses Back, the browser may load the page again, and text they typed but did not send may be gone. If a page has a long form, set `private, no-cache` on it.
- If a test compares a whole response header, it may need the new line.
- A type assertion for `http.Pusher` or `http.CloseNotifier` on the response writer now fails. Use `request.Context()` to learn that the client left, and `http.ResponseController` for what the writer can do.

**Changed: only the app's user can read a new database file.** `db.Open`, `rastrillo.OpenDB` and `Options.DBPath` now make a new file with mode 0600, and SQLite gives its `-wal` and `-shm` the same. Before, every user on the machine could read it if the directory's permissions and your umask allowed it. A file that is already there keeps its mode.

- If a backup or another program reads the database as a different user, it cannot open a new one. Run it as the app's user, or share a group. [Hosting elsewhere](/docs/hosting-elsewhere#a-plain-server) has the steps.
- To make an existing database private, stop the app and run `chmod 600` on the file, its `-wal` and its `-shm`. If systemd runs your app with `StateDirectory`, add `StateDirectoryMode=0700` to the service.

**Changed: a `PRAGMA` in a migration that `migrate.Apply` runs no longer changes your app's connection.** SQLite keeps a setting until the connection closes. So a `PRAGMA busy_timeout = 0` in one migration held for the migrations after it, and for everything your app wrote until it stopped, even when the migration failed. Now `Apply` restores the connection's settings after each migration. `Options.Migrations` and `rastrillo.OpenDB` do not change: a `PRAGMA` there still holds for your app.

- If your app needs a `PRAGMA` setting, set it on the writer in your own code. A migration runs only once, so a setting it made never lasted beyond the next start.
- If you pass `migrate.Pool` a pool with foreign keys off, they now stay off after a migration rebuilds a table. Before, the migration turned them on.

**Fixed: `csrf.Exempt` matches only the exact path you name.** It used to match an encoded spelling too, such as `/%68ook` for `/hook`, which your router can send to another route. Requests to that spelling now get CSRF protection. A path with a space or an accent still works, sent the way a URL has to encode it: `/caf%C3%A9` for `/café`.

- If a service posts to your webhook at any other spelling, it now gets a 403, because it does not come from a page of your app. Give it an address that encodes only what it must, in capitals: `/hook!`, not `/hook%21`, and `/caf%C3%A9`, not `/caf%c3%a9`.

**Changed: `csrf.Protect` checks every method except `GET`, `HEAD` and `OPTIONS`.** It used to check only `POST`, `PUT`, `PATCH` and `DELETE`, so any other method, such as `PROPFIND`, passed without the check.

- If a program that is not a browser calls your app with another method, inside the `csrf.Protect` group, it now gets a 403. Name the path with `csrf.Exempt` and check the caller's own credential there.

**Changed: the flash cookie is `Secure` when your app is served over HTTPS.** The browser then neither sends the notice over plain HTTP nor takes one from there. You change no code: `flash.Set` and `flash.Take` read the origin you gave `csrf.Protect` or your base path.

- Mount `csrf.Protect` before any middleware that sets or takes a flash. Middleware that runs earlier does not see the origin you gave it.
- On an HTTPS app, middleware outside `csrf.Protect` can no longer read `request.PathValue` for a route that an `http.ServeMux` inside it matched. Read it inside, or in the handler. `Pattern` and the parsed form are still there.
- If your origin is `https://` but you open the app over plain HTTP, notices no longer show there. Signing in did not work there either.
- If a test uses an `https://` origin with a plain HTTP server and a cookie jar, the jar no longer sends the notice back. Use an `http://` origin in that test.

**Fixed: sign out now reports when it fails.** If the database could not delete the session, `sessions.SignOut` still cleared the cookie, and the app went on as if the person was signed out. A copy of the cookie kept working. Now the response shows "Could not sign you out. Try again." with status 503. The browser keeps the cookie, and the session still works. The `auth` and `password` sign-out routes now respond the same way.

- If your handler calls `sessions.SignOut` and then writes a response, redirects or changes cookies, call the new `sessions.TrySignOut` instead and stop at the error. It returns the error and writes nothing.
- Until you do, code after `SignOut` still runs when signing out fails. What it writes is usually dropped, and a redirect makes Go log "superfluous response.WriteHeader call". But middleware that compresses or buffers the response can still send it.

**Changed: a session needs a subject.** `sessions.SignIn` and `sessions.Mint` now return `sessions.ErrNoSubject` when `Subject` is empty, and store nothing. A store that cannot sign anyone in, such as one that only verifies, still returns its own error. Before, everyone signed in that way shared one account. A stored session with an empty subject is now signed out at its next request, `List` does not show it, and `MintFor` does not copy it.

- If your app has one user and signs in with an empty `Subject`, set a fixed one, such as `"owner"`. That person signs in again once after you upgrade.
- If your app stores data under the subject, move what it stored under `""` to the new one.

**Fixed: signing out reaches every copy of a session after a sweep.** `sessions.Sweep` deleted every ended session, even one that a live session was copied from. Signing out of the original then missed that copy. `Sweep` now keeps such a session until the copy has ended.

- Copies made with `MintFor`, including those `vault` makes, were never missed, because they end when their original does. This matters if your own SQL adds copies to the `sessions` table.
- If it does, write `expires_at` in UTC, with whole seconds and ending in `Z`, such as `2026-12-24T12:00:00Z`. `Sweep` compares it as text, so it can take a live session for an ended one if its time is written another way.
- The kept row does not sign anyone in, and `List` does not show it.

**Changed: a crash answers a JSON client in JSON.** When a handler panics, a client whose `Accept` header includes `application/json` now gets a 500 with `{"status":500,"ref":"k3f9tq"}`, as it already did from `view.Fail`. The `ref` is the one in the log line. Before, it got your HTML error page, or plain text if you had none.

- `Options.ErrorPage` is no longer called for these clients. If yours checks `Accept` to write its own JSON after a panic, that code no longer runs, so make sure your client can read the answer above.
- Every other client still gets your error page, or plain text if you have none.

**Fixed: a JSON error is no longer cut short.** If a handler set `Content-Length` and then failed, the JSON error from `view.Fail`, `view.NotFound` or `view.Forbidden` kept that length. The handler's `Content-Length` is now removed.

**Changed: a generated form that is refused answers 422.** The pages that `rastrillo generate` writes from a manifest showed the form again with status 400. They now answer 422, as `action.RefusedShowing` does. A body that cannot be read still gets a 400.

- Run `go tool rastrillo generate` after you upgrade. Until you do, `rastrillo generate --check` fails, and the pages answer 400.
- If a test, or a program that posts to these pages, expects 400 for a refused field, change it to 422. `live.js` treats both alike.
- An action you ejected and edited by hand keeps its status. The parity test accepts both 400 and 422.

**Changed: a new migration that holds a zero byte stops the start.** SQLite skips everything after a zero byte and reports no error, so part of the file never ran, and Rastrillo recorded the whole file as done. Rastrillo now stops before it runs that file. The error names the migration and the line. Remove the byte and start again.

- A database that has already run such a file still starts, as long as you leave the file as it is and the database has its row in `rastrillo_migrations`. Put the statements that were skipped in a new migration.
- `Options.Migrations` and `rastrillo.OpenDB` run their SQL at every start, so a zero byte there now stops every start until you remove it. Do not only remove the byte: if a statement before it is an `ALTER TABLE ... ADD COLUMN` that has already run, the rest of that entry is still skipped. Put the statements that come after the byte in an entry of their own. They then run for the first time, so check them first.
- A new database stops at that file, because it has not run it yet. `rastrillo generate`, `rastrillo migration` and `migrate.Replay` stop at it too. If you also have databases that ran it, remove the zero byte and everything after it, and put the new file's `migrate.Checksum` in the migration's row in `rastrillo_migrations` in each of them.

**Changed: a `?` in the path of a new database is part of the file's name.** With `-db '/data/a?b.db'`, Rastrillo opened `/data/a`, and "database is locked" came at once instead of after 5 seconds. It now opens `/data/a?b.db`. This holds for `Options.DBPath`, `rastrillo.OpenDB` and `db.Open`. In a path that starts with `file:` or `:memory:`, what follows the `?` is still read as options.

- If your data is already in the file with the cut name, `/data/a`, and no file has the full name, your app still opens `/data/a`. It logs a warning that names both. Stop the app, then rename the database file and its `-wal` file, if present, to match the full path, or change the path to the existing file.
- If you put options in the path, such as `app.db?_pragma=cache_size(-8000)`, an existing `app.db` still opens, with the same warning. The driver's own options, such as `_pragma`, `_time_format` and `_txlock`, now all take effect. Before, the last one stopped the start or was lost. If `app.db` does not exist, Rastrillo creates a file whose name includes the options, and does not apply them. So start the app once with the plain path, `app.db`, before you add options.
- SQLite's own options, such as `mode=ro`, do nothing in a plain path. Pass `file:app.db?mode=ro` to `rastrillo.OpenDB` or `db.Open` instead, for a database that your app has opened before. Do not use a `file:` path for `Options.DBPath` or `-db` when `$STATE_DIRECTORY` is set, because Rastrillo puts that directory in front of it.

**Changed: a page from `routes.Get` answers `HEAD`.** It runs your action and answers with its status and headers, without the body. `Content-Length` can be missing. Before, it answered 405, unless your app used chi's `middleware.GetHead`.

- `HEAD` runs your guards and your action in full. If a `GET` action changes something, such as using up a one-time link, `HEAD` now does it too. Move that to a `POST`, or register your own `HEAD` route for that path.
- The request's method is still `HEAD`. If an action, a guard or middleware does something only for `GET`, check that it is right for `HEAD` too.
- If a `Get` action streams, a `HEAD` can now hold that connection open with nothing to send. Return early for `HEAD`, or register your own `HEAD` route for that path.
- Your own `HEAD` routes still answer, including a route that matches many paths, such as `/*`. Test it if you have a `HEAD` route for everything under a router that you mount, on the parent of that router.
- A `GET` route from `routes.Handle` still answers 405. In a scaffolded app that includes `/signin`, `/account/signin`, the faster sign-in offer and, if you mounted it, the page for API tokens.
- Call `action.NewRoutes` before you register a route on the router or call its `With` or `Group`, and pass it the router itself. Otherwise `HEAD` can still get a 405.
- Put middleware that changes the path, such as chi's `StripSlashes`, on the router before you call `NewRoutes`. Otherwise `HEAD` can reach another route than `GET` does.
- If you mount one route table inside another, each decides for itself. Where their paths overlap, `HEAD` can reach another page than `GET`.
- The gate in `signin` now sends a `HEAD` for a page to the sign-up step that a `GET` is sent to.
- If your app uses `middleware.GetHead`, `HEAD` already ran your `GET` routes, those from `routes.Handle` too. Two things change for it: the gate in `signin`, and the page at a `Route`'s own prefix, which got a 405.
- If a test expects 405 for `HEAD` on a page, update it.

**Changed: a static file no longer answers at a path with an extra slash or dot in it.** `/static/app.css/`, `/static/%2e/app.css` and `/static/%2fapp.css` used to serve `/static/app.css` too. They now get a 404. `/static//app.css` and `/static/./app.css` still redirect to the plain path.

- The links that `Assets.Path` makes for your files do not change. If you wrote a link to a static file by hand, check that it has no extra slash or dot. Check the names you pass to `Assets.Path` too: if no file has that exact name, `Assets.Path` returns `/` and the name you passed in.

**Fixed: `field-textarea` keeps a line break at the start of its value.** HTML removes the first line break inside a textarea. This made `field-textarea` lose a leading line break whenever it displayed and submitted the value. `rte-field` already kept it.

- If your app has compiled templates, run `go tool rastrillo generate` after you upgrade. Until you do, `rastrillo generate --check` fails.
- The markup now has a line break after the opening `<textarea>` tag, which the browser drops. If a test checks the value immediately after the tag, update it to expect a line break first.

**Fixed: two instances starting together with different SQL for the same migration no longer both start.** The second instance now refuses to start and names the migration, as it does when it starts later. Before, it skipped the migration and started without warning.

- This can stop an instance that used to start. If you see "was applied with different SQL", restore the migration's file and put the change in a new migration.
- You see the same error if the migration's row in `rastrillo_migrations` has a blank `checksum`, even if the SQL is the same. Rastrillo never writes a blank one. Before you change the file or the row, check what that migration did to the database.

**Fixed: an instance no longer refuses to start while another instance is setting up a new database.** It could stop with "this database has tables but no migration ledger". It now waits for the lock, then runs the remaining migrations.

**Fixed: a migration that adds its own row to `rastrillo_migrations` now runs.** Before, its work was rolled back and it was skipped at every start, with no warning. Rastrillo now keeps the work and writes the correct row over the migration's own.

- If your app has such a migration and your database has no record of it, it runs for the first time when you upgrade. Before you upgrade, check that its changes are still right for your database.

**Fixed: an app that was given its socket stops accepting connections when it shuts down.** This affects apps that get their listener from systemd or CARLOS (`LISTEN_FDS`). New connections were accepted during shutdown but never answered. They are now refused, or wait for the next instance if the socket's owner keeps it open.

- Such an app can now call `Serve` only once in a process. A second call returns an error, because the passed socket is closed by then. If your app restarts its server without exiting, restart the process, or unset `LISTEN_FDS` and set `Options.Socket` or `Options.Addr` before the second call.

**Fixed: two instances can start on a new database at the same time.** One of them could stop with "database is locked" while the other was making its first change. It now retries for 5 seconds. The final try can also wait up to 5 seconds for the lock. Startup can take up to 10 seconds before returning the same error.

**Fixed: a crash in your error page still gets an answer.** If a handler panicked and then `Options.ErrorPage` panicked too, the connection closed with no response. The visitor now gets a plain "Something went wrong." with status 500. Both crashes are in the log with the same `ref`, the second as "panic in the error page".

- If your error page had already sent part of its answer, the response keeps the status and headers it set, and may be incomplete. The visitor gets the part already sent, and usually the plain text after it. If the page had declared a `Content-Length`, the text can be missing. To avoid this, render the page first and send it when it is complete.
- The plain answer drops the `Cache-Control`, `Content-Encoding`, `ETag` and `Last-Modified` that were set for the page it replaces. The same goes for a crash in an app that has no error page. If middleware around `rastrillo.Handler` compresses the response, its `Content-Encoding` stays.

**Fixed: a broken flash cookie no longer stays in the browser.** `flash.Take` ignored a cookie whose value held a quote, a backslash or a letter with an accent, so the browser sent it back with every page. `Take` now clears it and shows no notice, as it does for any other broken value.

**Fixed: a static file whose name ends in 16 hex digits has a link that works.** For a file such as `static/data.0123456789abcdef`, `Assets.Path` made a link that `Assets.Handler` answered with 404.

**Fixed: a static file is not sent again when its `ETag` is on a second `If-None-Match` line.** `Assets.Handler` read only the first line. It now reads all of them and answers 304.

**Fixed: signing in sends one session cookie.** When the browser still had a cookie for a session that had ended, the answer to a sign-in held two: one that cleared the old session and one for the new. It now holds only the new one.

**Fixed: an incomplete file upload is refused.** If a `multipart/form-data` body stopped between two fields, `ReadForm` and `ReadBody` took it for a whole form, and your action could save half of it. They now answer 400 "Bad request.". The check is skipped if middleware parsed the body first, or if the `Content-Type` header is written in a way that only Go's form parser accepts.

- If your own program posts such a form, make sure it ends the body with the closing boundary, `--boundary--`. Browsers always do, and so does Go's `multipart.Writer` when you call `Close`.

**Fixed: a second start waits for the first one's migrations.** An instance that started while another was running migrations stopped after 5 seconds with "database is locked". `migrate.Apply` now waits for as long as the other instance keeps finishing migrations, and up to 30 seconds for each one. After that it stops, and the error says that another process holds the database's write lock.

- If one of your migrations takes longer than 30 seconds, a second instance that starts meanwhile still stops. Start it again when the first is done.
- Migrations in `Options.Migrations` or `rastrillo.OpenDB` now wait up to 30 seconds for each lock.
- The longer wait is for migrations only. Opening the database still waits 5 seconds for a lock, and so does what your app writes later.
- If the context you pass to `Apply` ends, the wait ends at once. Before, it could go on for 5 seconds more.

**Fixed: a foreign key without its unique index no longer stops the start.** SQLite can only check a foreign key that points at a primary key, or at columns with a unique index. If a migration rebuilt a table before another one added that index, your app stopped at every start with "foreign key mismatch". It now starts.

- After a rebuild, a row in any other table that points at a missing row still stops the start. The error names the table.
- `Apply` does not check the table that has such a key, nor the other keys of that table, even after a later migration adds the index. To check it yourself, run `PRAGMA foreign_key_check` once the index is there.
- SQLite itself still refuses to write to such a table while foreign keys are on, until the index is there.

## v0.65.0

**Added: agents offer you a design session.** When an agent builds you a new app, it now offers a short design session before it styles a page: a few questions, then two or three looks to choose from. If you say no, it still chooses a colour, a typeface and one idea that suit the app, and tells you what it chose. Either way, the look is written down in the app's `DESIGN.md`.

- New apps tell agents about this in their `AGENTS.md`. For an existing app, ask your agent to read `skill/look.md` and hold a design session.

## v0.64.0

**Added: a field for a person's name.** `field-name` asks for a whole name in one box and shows how it was read, with the other likely reading a tap away when it was a guess. Package `names` reads the post, stores the parts and says what to call somebody. [Names](/docs/forms#names) shows how to use it.

- `"Plain" true` draws First name and Last name boxes, for an admin typing somebody else's name.
- `static/` has two new files, `name.css` and `name.js`. An app made before this release gets them from `rastrillo doctor -fix`. Until then the field works, without its styles or the live reading.
- A page loads them only when it shows the field. A live page loads every component script, so it now loads `name.js` too: 6.1 kB gzipped.
- The template function `nameField` now belongs to Rastrillo. Rename yours if you have one.
- No native speaker has checked the longer Chinese, Cantonese, Korean, Vietnamese and Hungarian readings yet, so they may change.

## v0.63.0

**Changed: the sign-in card is one centred column at every width.** This comes with Fiesta 2.4.0. An existing app gets it when it upgrades and runs `rastrillo doctor -fix`.

**Changed: a new app's sign-in backdrop is drawn from its own name.** Every app used to start with the same picture. The app's `AGENTS.md` now also tells agents to brand the sign-in page before they hand the app over. Existing apps keep the backdrop in their `templates/stage.html`. To change it, define `backdrop` in `templates/signin.html`.

**Added: `rastrillo generate --check` warns about a stock sign-in backdrop.** `make ci` prints the warning while an app's `templates/stage.html` still draws the generated pattern and nothing replaces it. It never fails the check. You may see it for an existing app after you upgrade.

## v0.62.1

**Rich-text editor fixes**

- Typing immediately after pasting a picture no longer replaces it or the neighbouring picture.
- At the start of a line after a picture, Backspace selects the picture first. On an empty line, it removes the line and leaves the picture selected. At the start of the first list item, it takes the item out of the list. Backspace then selects the picture, and another press deletes it.
- The caret between blocks now uses the text colour, so it stays visible in dark and light mode.
- If a draft starts with a block your app defines, the editor places the caret after it. Typing or pasting keeps the block.

## v0.62.0

**Upgrade: run `rastrillo doctor -fix` and `rastrillo generate` after `go get`.** In order:

1. `go get amadan.net/rastrillo/rastrillo@v0.62.0`, then `go mod tidy`.
2. Commit your work, then run `GOTOOLCHAIN=go1.27.5 go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@v0.62.0` and `rastrillo doctor -fix`. Doctor copies Fiesta 2.3.0's files into `static/`, over any change of yours to those files that `vendoredIsMine` does not list, so read the diff. Until you run it, `TestVendoredAssetsMatchTheLibrary` fails in an app that has it.
3. If your app has compiled templates, run `go tool rastrillo generate`. Until you do, `rastrillo generate --check` fails.

An app made with `--scaffold bare` skips step 3. It still runs step 2 because it has Fiesta's files. If it was also made with `--design-system=false`, skip steps 2 and 3.

**Upgrade: `form.Field` can no longer be compared or used as a map key.** It has a new function field, `Normalize`, so `==`, `!=` and `map[form.Field]` on it no longer compile, and `json.Marshal` refuses it. Compare or key by `Name` instead. `form.Field`, `rastrillo.Column`, `rastrillo.Field` and `mail.ListMessage` have new fields, so name the fields in any literal of theirs that lists values by position.

**Changed: Rastrillo uses Fiesta 2.3.0.** An enhanced select in a modal or panel is removed from memory when the page removes it. Fiesta also adds the eight icons used by the rich-text toolbar.

**Added a rich-text field with optional pictures.** Use [`rte-field`](/docs/reference/rte) to edit HTML or Markdown. Writers can format text and links. With JavaScript off, the textarea keeps the source and a saved HTML draft opens with **Use HTML source** on. A new draft starts in plain text. Pass `"HTMLSource" false` for a prefilled plain-text draft.

To [enable pictures](/docs/reference/rte#pictures), set `rte.Field.Pictures` for the current writer and draft. Connect your own upload handler, reference check and renderer. Writers can choose, drop or paste files before the first save. The stored block contains only a reference and the writer’s description. Use `Field.Read` for save and preview so an unfinished upload or a missing required description stops submission.

To upgrade an existing form, follow these steps.

1. [Mount `rte.Assets()`](/docs/reference/rte#mounting-the-assets) and link `rte.css` and `rte-field.js` from your layout. Pass `Base` to the partial if the app runs under a path prefix.
2. For a generated editor, change the manifest field’s `kind` to `richtext` and optionally set `format = "markdown"`. If the field is also a list column, give it the same `kind` and `format`; `rastrillo generate` refuses fields whose form and list declarations disagree. Run `rastrillo generate` and commit the generated files. If you copied the form into `templates/`, replace its `field-textarea` call with the new `rte-field` call.
3. The database column stays the same. Before serving plain text as HTML, [convert the stored values once](/docs/reference/rte#switching-a-plain-text-column) so a literal `<` cannot hide words. Leave existing editor HTML as it is. The blog example rewrites its plain-text posts as HTML once per database at startup.

For forms you write yourself, `form.Field.Normalize` rewrites `Text` or `Textarea` input before validation and display. Use `rte.Field.NormalizeFor` for a text editor and `Render` to show its content. Use `Text` for search and `rte.Atom` for custom blocks or inline content.

The Go manifest API adds `rastrillo.RichText`, `rastrillo.FormatMarkdown` and `Format` on `Column` and `Field`. `ui.Pages` and `ui.Funcs` include `rteEditor`. The toolbar uses eight new icon names, `bold`, `italic`, `link`, `heading-2`, `heading-3`, `list`, `list-ordered` and `image`. The module ships a pinned copy of ProseMirror. The HTML reader uses `golang.org/x/net/html`.

**Added: HTML on list mail.** Set `ListMessage.HTML` to send a `multipart/alternative` message with the text part first and the HTML part second. The message keeps the list headers, including `List-Id`, the one-click unsubscribe pair, `Message-Id` and `Reply-To`. `Body` is still required. Without `HTML`, `SendList` behaves as before. If you wrap a sender, pass the whole message through and implement `SendsListHTML`. For the header requirements and reasons `SendList` can refuse HTML, see [HTML on list mail](/docs/reference/mail#html-on-list-mail).

**Added: stop background work by a deadline.** `Group.Shutdown(ctx)` stops a `background.Group` as `Stop` does, but waits only until `ctx` ends, and returns `ctx.Err()` if work is still running. Only the wait has a deadline; the work carries on until it returns or the process exits. `Group.Running()` names the work running now, so you can log what held a shutdown up. Use them when a deploy is waiting for your process to exit: `Stop` waits as long as the work takes, which kept one app's socket closed for 71 seconds. `Stop` still waits that long, and `Serve` still calls it, so an app on `Options.Background` waits as long as before; giving `Serve` a deadline is #699. One change to `Stop`: a `Loop` no longer starts another pass once its group is stopping. See [background](/docs/reference/background#stopping).

**Fixed: `budget test -require` judges subtests.** `-require` only ever saw top-level tests pass, so a required subtest (`TestHeadless/4c_rebase`) always read as "did not pass in this run", even when it passed. Now any test or subtest named in full counts. A required test must pass every time it ran in the stream: one that failed or skipped in any of its runs is refused, even with a pass beside it. This changes top-level names too: under v0.61.0 one pass anywhere in the run was enough, and now a required top-level test that failed or skipped in any of its runs is refused. Require the full name, for example `TestHeadless/4c_rebase`. If that subtest skips, the requirement fails even when `TestHeadless` passes. Requiring only `TestHeadless` still checks only the parent. Timing records still cover only top-level tests.

## v0.61.0

**Changed: a Rastrillo upgrade makes a security review due only when the newly required release has a security advisory the reviewed version does not cover.** Before, every minor upgrade did. `rastrillo security` now names that release when it says a review is due. The other times a review is due have not changed. In an app made earlier, change "on each Rastrillo minor upgrade" to "on a Rastrillo security upgrade" in `AGENTS.md`, or in `README.md` for a bare app.

## v0.60.0

**Fixed: a press on a busy proof-of-work button could do nothing.** This affects forms that solve their proof before they are sent, such as the email sign-in form in apps made by `rastrillo new`. If somebody pressed the spinner on the button and it disappeared before they let go, the form was not sent and they had to press again. Upgrade and deploy; nothing else changes.

**Added: your own line of help under the sign-in card's email field.** Pass `EmailHelp` to `signin` or `signin-view`, for example when some addresses sign in a different way. It shows only while the card asks for an email address. Nothing changes if you don't pass it. See [The sign-in screen](/docs/reference/ui#the-sign-in-screen).

## v0.59.0

**Fixed (security): the JavaScript crypto files check every public key.** Severity: medium. `seal`, `open` and `verify` from `crypto.JS()` now check that a public key is a valid point on its curve before using it, as Go already did. `keyring.JS()` and `vault.JS()` use the same file, so upgrade if you serve any of the three:

1. `go get amadan.net/rastrillo/rastrillo@v0.59.0`, then `go mod tidy`.
2. If you copied `crypto.mjs` into your own `static/`, copy it again.
3. Deploy, so that browsers get the new file.

An invalid key now throws `rastrillo/crypto: not a P-256 public key`, and `verify` returns `false`. Data you have already sealed still opens, and you do not need to encrypt it again.

**Upgrade: give an existing app the new icons and link previews.** New apps have them from the start (below). For an app made by v0.58.0 or earlier, in order:

1. Upgrade the module, then run `go mod tidy` and install the `rastrillo` command at the same version.
2. Commit your work, then run `rastrillo doctor -fix`. In your layouts it adds a call to the `site-head` partial. In your Go code it adds the app's name, a placeholder description and its origin. In `static/` it draws any of the seven files that are missing. It edits only code it recognises as `rastrillo new`'s, and prints what to add by hand for the rest. A sign-in page that still matches `rastrillo new`'s gains the app's icon.
3. Read the diff. Write your own description in `Site.Description`, and run `rastrillo brand --logo <file>` if you have a logo.
4. Run `rastrillo generate`. Until you do, `rastrillo generate --check` fails. In a `bare` app, run `go mod tidy` after it.

Nothing changes in your pages until you run step 2.

**Upgrade: some names now belong to Rastrillo.** If your app uses one of these for something else, rename yours:

- The template function `siteHead`. `ui.NewPages` refuses an app function with that name.
- The template `site-head`. One of your own replaces Rastrillo's partial.
- The templates `description`, `image`, `image-alt`, `share-title` and `share-path`. Once your layout calls `site-head` and your `ui.Site` has a `Name`, it reads a template by one of these names as what the page shares, such as its description.

`doctor -fix` does not add `site-head` while your app has one of these.

**Upgrade: check your own link-preview tags.** If a layout or a page already writes an `og:` or `twitter:` tag or a description, `doctor -fix` does not add `site-head`, because a chat app would read its tags before yours. `doctor` lists each tag and the block it becomes. Move them, then add `{{template "site-head" .}}` after the viewport tag yourself.

**Added: every new app has a favicon, icons and link previews.** `rastrillo new` draws a mark from the app's name, in its theme's colours, and writes a favicon, a home-screen icon, a web manifest and a 1200 by 630 preview card to `static/`. Every page's head links them, and has a description, `theme-color` and the Open Graph and Twitter card tags a chat app makes a preview from. The tab shows the app's name instead of "Hello". The name and description are `ui.Site` in `render.go`.

- A page changes what it shares with the blocks `description`, `image`, `image-alt`, `share-title` and `share-path`. [Icons and link previews](/docs/templates#icons-and-link-previews) has examples.
- A preview picture that is not a static file, such as an upload, needs its full `https://` address. Written as a path, it is left out.
- `og:url` never carries the query string.
- `og:locale` is left out when the page's language has no known region, as with plain `en`.
- Previews need the app's public address. New apps pass it with `ui.WithOrigin`, from `<APP>_ORIGIN`, or from the instance's own hostname on CARLOS.
- A link to a page behind sign-in previews with the app's name and links to its home page. The sign-in page now shows the app's mark.
- An app made with `--design-system=false` gets a title, a description and an inline favicon, and no preview.

**Added: `rastrillo brand` puts your logo on your app.** `rastrillo brand --logo <file>` makes every icon and the preview card from an SVG, or from a PNG or JPEG of at least 512 px on its short side. `rastrillo brand --redraw` draws them again from the app's name, after a rename or a change of theme. See [brand](/docs/reference/brand).

**Added: post-quantum encryption and signatures in Go.** They are designed to hold against a quantum computer. Encrypt to somebody's public key with `crypto.SealV2` and `OpenV2`, and sign with `SignV2` and `VerifyV2`. Use them for anything new; `Seal`, `Open`, `Sign` and `Verify` still work. Sealing combines ML-KEM-1024 with P-384, so an attacker has to break both, and signing uses ML-DSA-65. They arrived in v0.56.0, whose notes left them out. The output is larger, so check your columns, headers and body limits. Sealing adds 1,683 bytes, up from 93, and a signature is 3,311 bytes, up from 64.

**Added: `crypto.JSV2`, the same functions in the browser.** Serve its files, let your Content-Security-Policy run them, and import `/crypto/crypto-v2.mjs`. There is no build step. [The crypto reference](docs/site/reference/crypto.md) has the rest, and `skill/encrypt.md` covers it for coding agents.

```go
mux.Handle("GET /crypto/", http.StripPrefix("/crypto/",
	http.FileServerFS(crypto.JSV2())))

return rastrillo.Serve(rastrillo.Options{
	Mux:      mux,
	CSPAllow: crypto.JSV2CSPAllow(nil),
})
```

The browser's own ML-KEM and ML-DSA are used where they exist and pass a check. Otherwise the page loads `@noble/post-quantum` 0.7.1, a JavaScript library that comes with Rastrillo and has not been independently audited. Chromium always needs it to seal and open. In Chromium 159 slowed four times to stand in for a phone, the first seal took about 60 ms and later ones about 4 ms. With the library doing all the work, as in a browser without ML-KEM, those were about 150 ms and 7 ms. We have not measured a real phone.

`JSV2CSPAllow` lets the page run that one library file, by its SHA-256 hash. Three policies need more:

- If yours relies on `'unsafe-inline'` for scripts, allow your inline scripts by hash too. Browsers ignore `'unsafe-inline'` beside a hash.
- If a module worker uses these files, add `blob:` to the worker's own policy.
- If yours has `require-trusted-types-for 'script'`, add a default Trusted Types policy whose `createScriptURL` returns the library's `blob:` URL.

**Changed: `rastrillo doctor` reminds you of a drawn icon or a placeholder description.** If the app is for a real organisation or product, ask for its logo and a description. This is advice: it never changes the exit code.

**Changed: `Assets.Handler` serves a `.webmanifest` file as `application/manifest+json`.** Before, a server with no MIME table of its own sent it as plain text.

**Changed: `basepathtest.Leaks` checks `og:url` and `og:image`.** A preview address that starts with a single `/` and is outside the app's base path now counts as a leak. A full `https://` address is not checked.

- New dependency: `github.com/srwiley/oksvg` v0.1.0 and `github.com/srwiley/rasterx`, with `golang.org/x/image` v0.48.0. Only the `rastrillo` command uses them, to draw the icons. They are not built into your app.

## v0.58.0

**Changed: page weight no longer fails your build unless you ask it to.** `make perf` still weighs the framework CSS and JS each page loads. A page over its limit is now reported, with the files that make it heavy. If any page was reported without failing, one line at the end counts the pages over and names the heaviest. Nothing needs to change when you upgrade.

- To have it fail, add `weight * <bytes> <reason>` to `.rastrillo/budgets.txt`. Every page without a record of its own is then held to that many bytes.
- A weight record for one page still fails that page when it is over. If you added records only to get past the 16 kB default, you can delete them.
- When a page gets much lighter than its record, `make perf` suggests lowering or deleting the record. That no longer fails the build. Before, a record far above its page's weight, or for a page back under the default, failed the build.
- These still fail: a page that uses a style its own slice of the stylesheet left out, a weight record for a page that no longer exists, and `perftest.FirstLoad`, if you call it yourself.

**Fixed: a failed `make perf` no longer prints its list of measurements twice.** The list came once above the failure and once below it. Now it comes only below.

**Fixed: the steps for linking a page's own slice of the stylesheet load `fiesta.js` once.** They now say to remove its tag, which would otherwise load it a second time.

## v0.57.0

**Upgrade: raise your Go toolchain to 1.27.5.** In order:

1. `go get amadan.net/rastrillo/rastrillo@v0.57.0`, then `go mod tidy`.
2. Raise `GOTOOLCHAIN` in your Makefile to `go1.27.5`; new apps pin it. Go 1.27.4 has six standard-library advisories that Rastrillo's code reaches, and `make govulncheck` fails on them.
3. Commit your work, then run `GOTOOLCHAIN=go1.27.5 go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@v0.57.0` and `rastrillo doctor -fix`. Doctor copies Fiesta 2.2.0's files into `static/`, over any change of yours to those files that `vendoredIsMine` does not list, so read the diff. Until you run it, `TestVendoredAssetsMatchTheLibrary` fails in an app that has it.
4. If your app has compiled templates, run `go tool rastrillo generate`. Until you do, `rastrillo generate --check` fails.

An app made with `--scaffold bare` has no Makefile, no `vendoredIsMine` and no `rastrillo` tool line. Set `GOTOOLCHAIN` where you build it, and skip step 4. If it was also made with `--design-system=false`, skip step 3.

**Upgrade: two partials read new names from your data.** Check these if you pass a partial your own struct or map:

- `list-row-action` reads `Date` and `DateLabel`. A row that already has a `time.Time` named `Date` now shows it.
- `api-tokens` reads `Confirm`. If you already pass anything but false, zero or empty by that name, each revoke becomes a link to a page your app may not have.
- `api-tokens` calls `Revocable` on `Page`. `apitoken.PageData` has it. A struct of your own needs a `Revocable() bool` method or a `Revocable bool` field, or it fails to render, and a map needs a `Revocable` key or it shows no revoke buttons under the list.
- `ui.Funcs` gains `optTime`. Do not give a template function of your own that name.

**Upgrade: Go 1.27.5 reads some unusual form headers differently.** Browsers send none of these, so the forms on your pages are not affected. Check any other client that posts forms to your app, such as a script:

- A `Content-Type` that gives two different values for a parameter Go does not use, such as `charset`, was refused. It is now read.
- A multipart `Content-Type` with two different `boundary=` values is still a 400 from `action.ReadBody`. Code that calls `ParseForm` instead, generated create and edit actions included, now sees an empty form.
- A multipart boundary sent only as `boundary*=` or `boundary*0=` is now a 400 from `action.ReadBody`.
- A field name sent as `name*=` or `name*0=` is ignored. A part that also has a plain `name` now uses that one. A part that does not is skipped, with no error.
- A part whose file name is sent only in pieces, as `filename*0=` and `filename*1=`, is read as a text field, not a file. `filename*=` still works.
- A part whose `Content-Disposition` gives two different values for a parameter Go does not use was skipped. It is now read, so it can change which value you get when two parts share a name.

**Fixed: sign-in routes pass `rastrillo routes --check`.** `signin.Mount` now marks every route it registers with `route.PageOnly`. Before, an app that called `op.Define` failed the check on those routes and could not mark them, and `paritytest.Routes` failed on them too. If you filter them out of a parity test, remove the filter. The sign-in routes in your own `auth.go` are still yours to mark.

**Added: `list-row-action` takes a date.** Pass `Date`, a `time.Time` or a `*time.Time`, and the line under the name starts with a `<time>` whose title is the full date in the page's language. Pass your own words for it, such as "in 6 days", as `DateLabel`; without them it shows the date in the page's language. `Sub` follows the date. A zero time, or one before year 1, shows no date.

**Added: API token revokes can go through a confirm page.** Pass `"Confirm" true` to the `api-tokens` partial and each revoke becomes a link to the path it used to post to, with `?id=` for one token, `?agent=` for an agent and nothing for Revoke all. Mount a GET at each path that shows `confirm-form`, posting the same `id` or `agent` to your existing handler. If you set `RevokePath` or the other two paths, leave out any query or fragment. Without `Confirm`, revokes post straight from the list, as before.

**Fixed: the API token page offers Revoke all only when there is something to revoke.** `apitoken.PageData.Revocable()` says so: it is true for a live token or a connected agent. A token page at `/` now revokes at `/revoke`; it used to write `//revoke`, which a browser reads as another site.

**Fixed: an optional key behind a nil embedded pointer no longer fails the page.** The partial now reads it as missing.

**Changed: Rastrillo uses Fiesta 2.2.0.** In the API token list, a long name or token ID wraps instead of running under the Expired or Revoked pill. On a phone, that pill sits on its own line, so the row's height changes. An enhanced date or time field tells a screen reader when it is required or invalid. In a data table you write yourself, a status pill in a `<td>` stays on one line and the table scrolls instead, unless the pill is too wide to fit.

**Changed: the skill covers two mistakes agents made.** `skill/design.md` now says that utilities such as `rst-sr-only` are classes, not attributes, and that linked records on a phone want `list-row-action` rows rather than a table.

## v0.56.0

**Upgrade: Rastrillo now needs Go 1.27.** After `go get`:

1. `go mod tidy`. It raises the `go` line in your `go.mod` to at least `1.27.0`.
2. Raise `GOTOOLCHAIN` in your Makefile to a Go 1.27 release; new apps pin `go1.27.4`. With an older one, the build stops with `requires go >= 1.27.0`.
3. If your Makefile still pins Staticcheck v0.7.0, change its `STATICCHECK` line to `honnef.co/go/tools/cmd/staticcheck@v0.8.2`. v0.7.0 cannot read Go 1.27's packages and fails on every one.
4. If your app has compiled templates, run `go tool rastrillo generate`. It runs the `rastrillo` your `go.mod` now requires. A `rastrillo` installed before the upgrade prints `templates not compiled` and leaves them as they were. If `go.mod` has no `tool` line for `rastrillo`, install the command at your new version first, with `go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@<version>`, and run `rastrillo generate`. Until the templates are generated again, `rastrillo generate --check` fails and those pages render through `html/template`.
5. If your app was made with sign-in and `make fix-check` now fails on `signin_test.go`, run `go fix -tags browser,perf ./...`, then rename the `v` it writes to `body`, or `make code` fails.

**Added: transactional mail as text plus HTML, and a branded sign-in email.** `mail.SendMessage(ctx, sender, mail.Message{To, Subject, Text, HTML})` sends the text and the HTML as `multipart/alternative`, text first, each part UTF-8 and quoted-printable, through SMTP and CARLOS mail submission. A `Sender` that only implements `Send`, such as a wrapper of your own, gets the text, and `mail.Logged` logs the text alone. Build the HTML with `mail.Transactional(brand, content)`, which lays out a `mail.Content` (a heading, paragraphs, a button to a link and the link printed under it) in a `mail.Brand` (a name or logo, an accent colour for the button, a footer) with Fiesta's transactional email layout. Give it the same words as the text. Set `auth.Config.Brand` and the sign-in email goes out this way, with your `Subject` as the heading, your `Body`'s paragraphs and a Sign in button in the request's language, drawn only when `Body` shows the link standing alone; its text part is unchanged. Nothing changes unless you set `Brand` or call `SendMessage`. `SendList` stays text. The [mail reference](/docs/reference/mail#html-for-one-person) has the rules for logos and colours. A program that imports `mail` but not `ui` now links Fiesta's files, which took a mail-only program from 7.7 MB to 10.6 MB.

**Changed: Rastrillo uses Fiesta 2.1.0.** It adds the email layout. Every stylesheet and script Rastrillo serves is unchanged.

**Changed: first-load weights are measured at gzip level 8.** On Go 1.27, gzip's default level writes up to 7% more than it did on Go 1.26 for the framework's CSS. `perftest.FirstLoad` now weighs at level 8, which on Go 1.27 is within 1% of Go 1.26's default for every framework file, so weights and budgets read as they did. CARLOS's edge is built with Go 1.26 today and compresses at the default level, so a file it compresses weighs what `FirstLoad` reports. Built with Go 1.27 at the same level, it would send up to 7% more CSS than that. When the edge moves to Go 1.27, its level has to be chosen again and these weights compared with what it sends.

## v0.55.1

**Added:** a [security reviews](/docs/security) page explaining when a review is due, where to find the review log in `.rastrillo/security-reviews.txt`, and how to run `make security`.

**Fixed:** `outbox.Box.Transaction` signals `Changed` after a commit that enqueues work, including when `fn` enqueues through a transaction with a swapped context.

## v0.55.0

### Security advisory

v0.55.0 fixes 51 findings from Rastrillo's December 2026 security review, a three-model review (Fable, Astra and GLM-5.3) of the library, of twelve apps built with it, and of its skill and docs. Two are high, 31 medium and 18 low; none is critical.

- **Affected:** `amadan.net/rastrillo/rastrillo` v0.54.0 and earlier, and apps made by `rastrillo new` at those versions.
- **Fixed in:** v0.55.0. Upgrade with the steps that follow.
- **High, F029:** a visitor who had not signed in could read, create, change and delete the records of a generated resource with no owner scope, mounted as the manifest guide showed.
- **High, F075:** whoever held an `S3.PresignPut` upload address could replace the bytes of any stored blob, including with a page that runs script.

The full advisory, with each finding's impact, fix and upgrade action, and the review's scope and limits: [docs/security-reviews/2026-12.md](https://github.com/rastrilloorg/rastrillo/blob/v0.55.0/docs/security-reviews/2026-12.md).

### Upgrading and what changed

A security release. It fixes what Rastrillo's first security review found, and gives apps a review log of their own and `rastrillo security` to say when a review is due. Several fixes change behaviour or need a change in your app; they come first. Most apps need only steps 1 to 4:

1. `go get amadan.net/rastrillo/rastrillo@v0.55.0` and `go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@v0.55.0`.
2. `rastrillo doctor -fix`. It gives the test session in the scaffold's `api_test.go` a sign-in time, which that test now needs.
3. If the app has generated code (`gen/`), `rastrillo generate`. Until you run it, the app does not build.
4. `rastrillo security -init`, to start the app's review log.
5. With OAuth: wire `apitoken.Config.End` and `Connected`, and rename `oauth.Config.Hops` to `TrustedProxyHops`.
6. With a Microsoft `oidc` connection: set `AllowedDomains`, or release Entra's `xms_edov` claim.
7. Off CARLOS behind a proxy of your own: set `TrustedProxyHops` in `auth.Config` and `signin.Config`, and `live.Config.Viewer`.
8. With an SMTP relay on another host that offers no STARTTLS: give it TLS, or set `<APP>_SMTP_PLAINTEXT=1`.
9. With `S3.PresignPut`: move to `PresignUpload` and `CommitUpload`, wait out the longest TTL you gave `PresignPut` or rotate the bucket's credentials, and check that stored objects hold the bytes their keys name.

**Upgrade: run `rastrillo generate`; a visitor who has not signed in can no longer use a resource with no owner scope.** `op.DefaultPolicy` now refuses an anonymous caller every operation, reads included, on a resource with no owner scope. The app itself (the zero `Actor`) and signed-in people keep access, and tokens stay refused as before. A page that serves such a resource to visitors, generated or through `op.Check`, now answers 403: mount it behind sign-in, allow it in `Authorize`, or wrap your policy with the new `op.PublicReads(policy, resources...)`, which lets page callers read the named resources and sends everything else to `policy` (nil means `DefaultPolicy`). `sessions.ActorFrom` is removed, so a `gen/router.go` generated before this release does not build until you run `rastrillo generate`; `make ci`'s `generate --check` flags it too. Code that called it uses `sessions.PageActor(request, rastrillo.Actor{})` or `sessions.Current`. A visitor is now `rastrillo.Actor{Anonymous: true}`, not the zero `Actor`, and `Actor.String()` writes `anonymous` for it, so audit entries for visitors read `anonymous`, not `app`. A hand-written `action.Routes` handler that tests `actor == rastrillo.Actor{}` for "not signed in" must test `actor.Anonymous`. A stamped or factory actor that names nobody no longer overrides the session. New apps' `api.go` lets only the people listed in `<APP>_ADMINS` (comma-separated) use a resource with no scope; set it when you deploy. Existing apps keep their own `authorize`, where any signed-in person still passes `DefaultPolicy` on an unscoped resource: add a role check like the scaffold's if only admins should. The manifest guide now mounts generated screens behind the session guard, and sends an app without sign-in to add it first.

**Upgrade: `S3.PresignPut` is replaced by `PresignUpload` and `CommitUpload`, and presigned GETs download.** `PresignUpload(size, ttl)` signs a PUT of exactly `size` bytes to a staging key under `<prefix>uploads/` and returns an `Upload{ID, URL, Size}`; it refuses a size over the store's `MaxSize` with `ErrTooLarge`. Keep the `Upload` with the person it was made for. After the client's PUT, `CommitUpload(ctx, upload, contentType)` reads the staged bytes, stores them with `Put` under their own hash, deletes the staged object and returns the `Ref`. It returns `ErrNotFound` when nothing is staged or the upload was already committed (a plain error instead when the credentials lack `s3:ListBucket`, since S3 then answers 403), and the new `ErrUploadSize` when the staged bytes are not `Size` long. A commit copies the bytes from the bucket through the app and back once, and needs the temporary disk `Put` uses. Code that called `PresignPut` no longer compiles. Addresses `PresignPut` signed before the upgrade stay valid until they expire: wait out the longest TTL you gave it, or rotate the bucket's credentials. If you used `PresignPut`, check that every object under your prefix hashes to its key, and quarantine any that does not; [the blobs reference](/docs/reference/blobs) says how. Add a lifecycle rule that expires `<prefix>uploads/`, once you have checked nothing else is stored there. `PresignGet` now signs `response-content-disposition=attachment`, so a presigned GET opened as a page downloads instead of showing, whatever type the object was stored with; `<img>`, `<video>` and `<audio>` still show it. Check that your S3 backend honours that override, on ranged (206) answers as well as whole ones.

**Upgrade: a session is recent only by its `AuthTime`.** `sessions.Fresh`, and so `sessions.RequireFresh`, `auth.RequireFreshSession` and OAuth approval, no longer fall back to the time the session row was made. A zero `AuthTime`, oidc's mark for an unknown sign-in time, or a time in the future is never recent. A session from a passkey that did not verify the person's identity (`passkey.MethodUnverified`) is not recent, however new, and nor is one where such a passkey finished a Keymail or OpenID sign-in at the second-factor gate. It proves that the person holds the key, not who they are, so they must prove their identity another way, such as with an emailed link, which the step-up now offers. Every Rastrillo way in records `AuthTime`. If your own sign-in code calls `SignIn` or `Mint`, set `AuthTime: time.Now()` when the credential checks out, or every freshness gate refuses the session and sends the person back through that same code. The scaffold's `api_test.go` mints a session with no `AuthTime` behind `RequireFresh` and fails after upgrading: `rastrillo doctor -fix` adds `AuthTime: time.Now()` and imports `time`, and points out any other session in that file it cannot edit. Sessions minted before the upgrade without `AuthTime` are asked to sign in again at the next freshness gate. A Keymail sign-in whose server reports no `auth_time` now has no `AuthTime` either, so freshness gates and OAuth approval send that person to sign in by emailed link (`force=1`). New `sessions.StepUp(sess)` returns the query a freshness gate adds to the sign-in address, and `sessions.ReauthByLink(sess)` says when only a link can prove a time.

**Upgrade: an `apitoken` store with `Grant` needs `End` and `Connected`.** Wire them to the `oauth` server beside `Grant`: `End: func(ctx context.Context, subject string, agent apitoken.AgentName) error { return server.EndAgent(ctx, subject, agent) }` and `Connected: func(ctx context.Context, subject string) ([]string, error) { return server.ConnectedAgents(ctx, subject) }`. `apitoken.New` refuses `Grant` without both. The agent is an `apitoken.AgentName` (`apitoken.AllAgents` for every connection), so wiring written for a connection ID does not compile. `RevokeAll` and `RevokeAgent`, and so the token page's revoke buttons, now end the person's OAuth connections, those for that agent or all of them, as well as revoking their tokens; a connection approved but not yet exchanged for its first token ends too, and one that fails to end does not stop the rest. The token page now offers a revoke button for each connected agent, even when the person has no personal token.

**Upgrade: a Microsoft `oidc` connection needs `AllowedDomains` or Entra's `xms_edov` claim.** Entra's tokens do not say whether an address is verified. `Admitted` now refuses an address whose verification the token does not state unless its domain is one of `Connection.AllowedDomains` (exact, case-insensitive, no subdomains), or the new `Identity.DomainVerified` is `Asserted`. Set `AllowedDomains` on each Microsoft connection to the tenant's verified domains, or release the `xms_edov` optional claim from the app registration, which fills `DomainVerified` for an address from `email`. Until you do, every Microsoft sign-in is refused. `DomainVerified` admits; it never sets `AddressVerified`. Key `Admit` on `(Issuer, Subject)`, and never link a new pair to an existing account by address: link only a pair the operator provisioned, or one the person confirms while signed in another way.

**Upgrade: `oauth.Config.Hops` is now `TrustedProxyHops`, a `*int`.** It works as `auth`'s does: nil means 1 on CARLOS and 0 elsewhere, so on CARLOS the registration limit and the device flow's code requests now count each visitor instead of the edge. Behind a proxy of your own, pass the value you give `auth`. A registration whose body is not valid metadata, or a device request whose form cannot be read, no longer counts toward the limit.

**Added: `<APP>_TRUSTED_PROXY_HOPS` in new apps with sign-in.** A new app's `auth.go` reads it and gives the number to `auth.Config` and `signin.Config` as `TrustedProxyHops`, and to its live hub as `Viewer`, so behind a proxy of your own, each visitor has their own sign-in budget and share of live streams. Unset keeps the old behaviour: 1 hop on CARLOS, 0 elsewhere. A value that is not a whole number of zero or more is logged and ignored. Existing apps behind their own proxy should set `TrustedProxyHops` to the same number in both configs, and `live.Config.Viewer` to `live.ViewerByAddress` with that number; Hosting elsewhere says how.

**Upgrade: new apps no longer sign in with an authenticator code alone, and `signin.New` refuses that way on an instance key made up per run.** The scaffold's `newSignins` now turns on `signin.Passkey | signin.Passphrase`; an authenticator app still works as a second factor. Existing apps keep the ways their `auth.go` names; to match new apps, take `signin.Authenticator` out of `newSignins`. Signing in with a code alone is now an opt-in, and the sign-in guide says what it risks. New `signin.Config.EphemeralKey` says the instance key was made up for this run; with it set, `signin.New` refuses `signin.Authenticator` and names `<APP>_INSTANCE_KEY` as the setting to add, since every enrolled authenticator would stop working at the next start. New apps pass it. Without the authenticator way, a made-up key is still accepted.

**Upgrade: mail refuses to send in the clear to a relay on another host.** An SMTP relay that is not `localhost` or a loopback address must offer STARTTLS, or the send fails. If you trust the network between the app and the relay, set `<APP>_SMTP_PLAINTEXT=1`, which `mail.FromEnv` and `FromCarlos` read. CARLOS's own mail, relays you sign in to (which already needed TLS) and relays on loopback are unaffected. `mail.SMTP` has no opt-out.

**Upgrade: the scheme and locale switchers read a small form, and wait 10 seconds for it.** `POST /_theme` and `POST /_locale` accept only `application/x-www-form-urlencoded` (415 otherwise) and at most 4 KiB (413), and a form that has not arrived within 10 seconds gets 400. The framework's own switcher partials already post that way.

**Upgrade: `db.Open` and `eventlog.Open` refuse a database that does not store text as UTF-8.** UTF-8 is SQLite's default, and `db.Open` has always created UTF-8 databases, so a UTF-16 file was made by something else. Keep such a file and open an issue. Do not convert it with `.dump` or `.recover`, which cut text at its first NUL. The db reference's "A UTF-16 database" section says more.

**Upgrade: `rastrillo dev` serves on 127.0.0.1:8080, and logged mail shows its text only under `rastrillo dev` on loopback.** With no SMTP relay configured, `mail.Logged` (what `mail.FromEnv` and `auth` fall back to) prints a message's text, and a list message's unsubscribe address, only while the app runs under `rastrillo dev`, which sets `RASTRILLO_DEV=1`, and listens on loopback addresses alone. Anywhere else it logs `(not shown: …)`, including a live app on 127.0.0.1 behind its own proxy, and once a process listens anywhere but loopback it withholds for good. `rastrillo.Serve` tells `mail` where it listens through the new `mail.ListeningOn`; an app that serves some other way shows nothing until it calls that. A deployed app with no relay therefore no longer prints sign-in links: configure SMTP. So that local sign-in keeps working, `rastrillo dev` now passes `-addr 127.0.0.1:8080` to the app unless `-addr`, `-socket` or `$PORT` says otherwise. To reach a dev server from another device, give the app an address after `--`, such as `rastrillo dev -- -addr 192.0.2.10:8080`; links are then withheld.

**Upgrade: live streams are limited per viewer.** `live.Config.MaxStreamsPerViewer` caps one viewer's open streams (default 32, or half of `MaxStreams` when that is smaller); past it a stream answers 429. `Config.Viewer` says who the viewer is. The default is the client's address, trusting one hop on CARLOS and none elsewhere, with IPv6 grouped by /64. Off CARLOS behind a proxy of your own, every visitor has the proxy's address and shares 32 streams until you set `Viewer: live.ViewerByAddress(1)`, or the number of proxies you run.

**Upgrade: a `blobs` store refuses an upload over 32 MiB.** `Put` returns the new `ErrTooLarge` past `blobs.MaxSize` (32 MiB); set `S3Config.MaxSize` to allow more on S3. `Inline` and `Sealed` stores cap too (`Sealed` takes 28 bytes less plaintext). `S3` and `Dir` stores now spool an upload to a temporary file while hashing it instead of holding it in memory, so `S3.Put` needs a writable temporary directory.

**Added: `blobs.Serve`. Serve uploads with it.** `blobs.Serve(response, request, store, ref)` answers with the blob. An image, plain text, audio or video is served inline as itself when its first bytes are that type; anything else, PDF included, is served as `application/octet-stream` and a download. Every answer carries `nosniff` and a sandboxing Content-Security-Policy. An app that serves blobs with `Get` and `ref.ContentType` should move to `Serve`. AVIF, and MP3 without an ID3 tag, download, because Go cannot recognise their bytes. `Put` now records one spelling of a type: lower case, `charset` the only parameter, `application/octet-stream` when it cannot be parsed. An S3 `Put` no longer overwrites a stored object: it sends `If-None-Match: *`, and when the object exists, reads it back and replaces it only if its bytes or label are wrong, so a duplicate upload may cost one GET. It labels an object with its type only when `Serve` would show it, so a presigned GET of any other file downloads. Identical uploads share one blob: delete a hash only when no other row holds it, under a lock that also covers inserts (the blobs reference says how).

**Changed: the API gate reads a request's body before the handler runs, then checks the credential again.** After `Verify`, the gate reads the whole body (up to `MaxBody`), then calls `Recheck`, or `Verify` again for a verifier that is not a `Rechecker`, compares the holder, and on the tree runs `Admit` again. A refusal is the gate's own 401, 403 or 503 and no handler runs, on the JSON door and MCP alike. Otherwise the handler, `op.Check` and MCP's calls run as the fresh actor, and read the body from memory, so each request holds up to `MaxBody` in memory before its handler runs. The gate holds the cap itself on the bytes it reads, whatever a `Before` middleware did to the body, and answers a body over it with 413, before a handler's own 415 check. A body that is cut off is answered with 422, never handed to a handler. Only `http.NoBody` skips the check; an HTTP/2 stream can say its length is 0 and stay open. This costs one more `Recheck` (or `Verify`) for each request with a body.

**Upgrade: `make release` in new apps reads the version as a value, and refuses one with other characters.** The scaffold's Makefile hands `VERSION` to `release` and `version-check` through the environment, and the recipes read `"$$VERSION"`. `version-check` refuses a version with anything but letters, digits and `. _ + -`, so `make release VERSION=release/1` now stops. If your app's `release` target reads `$(VERSION)`, copy the `VERSION` lines and the `release` and `version-check` targets from a new app's Makefile; the README's release section shows them.

**Changed: Rastrillo's releases check their binaries against the signed tag's source.** `make release TAG=` refuses a tag that is not a version (`v1.2.3`, `v1.2.3-rc.1`), checks that the tag's signature names that tag, and, through the new `hack/modsum`, refuses a binary whose module hash, `go.mod` or dependencies differ from the signed commit's. Copying a release from one forge to the other checks the signature and each platform's binary before anything is unpacked or uploaded. The published files are made as before.

**Changed: one guess budget per account for every authenticator code.** `totp` keeps a budget per account in the new `totp_guesses` table (migration `totp/0002_guesses`, applied at start): five guesses, then one more every 20 minutes. A right code costs nothing, the budget never locks anyone out, and the emailed link never touches it. Every check of an authenticator code draws on it: the second-factor sign-in, `StepUp` (which loses its own 10-per-15-minutes limit), `Check`, and the new `CheckAs(account, subject, code)`; each returns the new `ErrSlowed` when no guess is due, and confirm pages get `?totp=wait` (say something like "Too many tries. Wait a few minutes and try again."). signin's code door draws on the same budget, so after five wrong codes the next one waits 20 minutes, where before the account paused for 15; passphrases keep that pause. `secondfactor.Gate.Guess` spends one of a half-session's five attempts before the proof is checked, and gives it back when the check fails with an error; totp and the recovery form use it, and `Complete` refuses an expired half-session. `Strike` stays for other factors. `Handlers.Sweep`, which `Signins.Sweep` calls, forgets full budgets.

**Changed: adding a passkey and enrolling with the vault need a recent sign-in.** `passkey.Config.RegisterWithin` (default 10 minutes): `RegisterBegin` and `RegisterFinish` answer 401 `re-authentication required` for an older session, or for one from a passkey without user verification. Mount your add-passkey page behind `RequireFresh` with the same age, so people confirm before they press. signin's own add page already worked this way. A passkey can no longer confirm a sign-in that a passkey started; that answers 400. `vault.Handoff.EnrolWithin` (default 10 minutes) refuses `Enrol` from an older session with 403. The token `Enrol` hands out is now a copy of the session, made with the new `sessions.MintFor`: it has the session's method and sign-in time, expires no later, and ends when the session signs out, rotates or is revoked. That adds a `parent_hash` column to `sessions` (migration `sessions/0002_parent`, applied at start).

**Changed: sign-in forms read at most 64 KiB.** `auth`'s form handlers (`Begin`, the link's `Verify`, sign-out, sign-out everywhere and `Forget`), signin's doors and `password`'s sign-in and sign-up read at most 64 KiB of a body; a longer one reads as a malformed form. The vault's `Restore` reads at most 16 KiB.

**Fixed: signin's sweep clears abandoned passkey challenges.** `Signins.Sweep` now runs `passkey.Sweep` too when passkeys are on, so the scaffold's sweep loop clears them with no change. If you mount `passkey`'s discover pair yourself, call `passkey.Sweep` from your sweep.

**Changed: the API tree runs the policy before a route's `Handle`.** It calls `op.Check` with the route's operation and `Config.Authorize` first, and answers its refusal, so a hand-written `api.Route` no longer has to call `op.Check` itself. Generated routes and `api.Operations` already checked first; they now check twice.

**Changed: an OAuth registration's redirect addresses may total 4,096 bytes.** `POST /oauth/register` refuses more with `invalid_redirect_uri`.

**Added: `auth.Allowed`, so suspending someone can stop their API tokens.** In records mode, suspending a person stops their sign-in and cookies, but not tokens, until you wire this. Set `apitoken.Config.Allowed` to `auth`'s `Allowed`, and call it from `oauth.Config.Allowed`: it refuses a suspended or unknown user in records mode, and allows everyone with a database.

**Changed: a live fragment sends only regions the page shows.** `live.Render` (and so `ui.Pages.Render`) runs the page's entry template and sends each requested region as the element with that id in the page, so a region the page does not show is never sent, and one the page skips never runs. A region whose root element lacks an `id` equal to its name is not sent; live.js already needed that id. When the page shows none of the requested regions, a GET gets 204 and `Rastrillo-Location`, so live.js reloads the page, and a form gets the whole page with its status. A page nested deeper than 512 elements is answered the same way. `ExecuteRegions`, `WriteRegions` and `Pages.WriteRegions` still render a region alone; their documentation says so.

**Changed: `Assets.Handler` answers 404 for a path with a `..` element.** It splits on `/` and `\` and refuses before cleaning the path, so it stays inside an embedded file system such as the scaffold's. An `os.DirFS` still follows symbolic links, so a link under `static/` serves its target.

**Changed: `eventlog.EventsByPrefix` matches the prefix byte for byte.** Case counts, and `%` or `_` in a stream name is only itself. Generated stores use lowercase prefixes and are unaffected; hand-written code that relied on a case-insensitive prefix now gets only streams with the exact case.

**Added: `rastrillo security` and a security review log.** New apps have `.rastrillo/security-reviews.txt`, one line per review. `rastrillo security [--strict] [--init] [dir]` prints whether a review is due: none is recorded, the last full one is 90 days old or more, or the app now requires a different minor version of Rastrillo than the one reviewed. It also prints the last full review's date, version and open findings. `--strict` exits 1 when a review is due; `--init` writes the log for an app made before this release. `make ci` in new apps runs it through a `make security` target that never fails the gate, and `rastrillo doctor` ends its report with the same line. New apps' AGENTS.md (README for bare apps) tells an agent to run `make security` at the start of a session and offer a review when one is due. In an existing app, run `rastrillo security -init`, and copy the `security` target and its place in `ci` from a new app's Makefile.

**Added: `skill/security.md`.** It says when an app needs a review and how to record one, and gives the brief for a capable model from a different provider to review the app against: data scoped to its owner, every operation through `op.Check` and its policy, pages and forms inside `csrf.Protect`, no long-lived credential in a URL, bounded and type-checked uploads, parameterised SQL, no `template.HTML` from input, outbound fetches through the guarded fetcher, and limits on work anyone can trigger. SKILL.md tells agents to check at the start of a session. The data, forms, API, live, MCP and sign-in topics now carry what the review taught: shared rows checked inside the write, upload quotas per owner, blob deletes only under a lock, and budgets for public forms.

**Added: the `ratelimit` package, a budget for public forms.** `ratelimit.Schema` adds the `ratelimit_hits` table; merge it into `BootSchema`. `ratelimit.New(db, window)` builds a `Limiter`, and `Limiter.Take(ctx, now, budgets...)` counts one request against every `Budget{Key, Limit}`, or, when any is spent, counts nothing and returns false, in one transaction, so parallel requests cannot all get in. Give a form anyone can post to one budget per visitor (`"ip:"` and the visitor's address) and one per target (`"team:"` and its id), and sweep from the app's sweep loop. Each count is deleted when its own window ends, so sweeping any one limiter is enough, and an hourly sweep leaves a daily budget whole. It counts with the same code as `signin`'s sign-in limit, which now lives in one place.

**Added: `clientip.Hops`.** It turns a `TrustedProxyHops` setting into the count `clientip.From` takes, the way `auth`, `signin` and `oauth` do (nil is 1 on CARLOS, 0 elsewhere), so an app's own limits count the same visitor as sign-in.

**Added: a daily vulnerability check, and a review cadence for Rastrillo itself.** Rastrillo's CI runs `make govulncheck` every day, not only when a commit is pushed. CONTRIBUTING now has Rastrillo reviewed by three models from different providers every quarter, keeps findings private until they are fixed, and ships high and critical fixes in a release with an advisory.

## v0.54.0

**Added: the OAuth device flow (RFC 8628), off by default.** Upgrading breaks custom `Store` implementations, which must add `SaveDevice`, `DeviceByUser`, `AnswerDevice` and `PollDevice`, and the `oauth/0002_devices` migration runs even when devices are off. With `oauth.Config.Devices`, an agent that is not the person's browser can connect: it posts to `/oauth/device_authorization` for a device code and an eight-letter user code, the person types the code at `/oauth/device` (or opens `verification_uri_complete`) and approves it on the same approval page, and the agent polls `/oauth/token` with the `urn:ietf:params:oauth:grant-type:device_code` grant. `/oauth/token` issues tokens for a device code once; a second request with that code fails and ends the connection. The server metadata gains `device_authorization_endpoint`. Dynamic client registration accepts the device grant without `redirect_uris`. `Routes` adds three routes, two of them `Browser`. `Page` gains the kinds `"device"` and `"approved"` and the fields `Device` and `UserCode`: an app that turns devices on must draw them. The migration adds the `oauth_devices` table and `oauth_pending.device`.

**Added: the `outbox` package, a durable outbox.** `outbox.Schema` adds the `rastrillo_outbox` table: one row per delivery, with an id that is never reused, a unique `(kind, key)`, a state, an attempt count, and Unix-second times. Merge it into `BootSchema`. The table is declared personal, owned by its `owner` column, erased by deleting the row, and left out of the audit log. `outbox.New` opens a `Box`; `outbox.Register` declares a kind of delivery (name, `Send`, retry waits, attempt limit, timeout, and what to do when the outcome is unknown); `Queue.Enqueue` writes the row inside your transaction, with `Owner` and `At` options and a unique key per kind that makes retries safe; `Box.Transaction` runs your change and kicks the drain after commit. `Box.Drain` runs one delivery pass. It settles sends whose lease expired: the row is held or queued again according to the kind's `Uncertain` policy. If no kind on the box handles the row, it is held. The pass then claims due rows for registered kinds, one at a time under a lease. It calls `Send` outside any transaction and records each result. A lease prevents two passes from claiming the same row at once. If a send outlasts its lease, another pass can claim the row while the first send is still running. `Send` can return `Permanent`, `Uncertain`, `RetryAfter`, `Pause` or `Skip` to say what happens next; a plain error is retried with backoff until `MaxAttempts`, while `RetryAfter` and `Pause` always queue the row again. A panic in `Send` counts as `Uncertain`, and a payload that no longer decodes fails the row. `Box.Start` settles expired leases, then starts a pass on `Config.Background` without waiting for it, so sending the backlog does not delay the app's start; that pass delivers what came due while the instance slept. Further passes run on the group: after each commit through `Box.Transaction` (or `Box.Kick`), on a timer for the earliest future due time, and every minute. The minute pass also deletes `sent` and `cancelled` rows 30 days after they finished, up to 500 at a time; `failed` and `held` rows stay. Stopping the group lets the send in progress finish and leaves the rest queued. `Box.NextDue` says when the box next has work (a paused kind's rows count from the end of the pause), and `Box.Changed` signals when it may have moved: after a commit through `Box.Transaction` that enqueued, after each claim, and after a pass that moved it. `Box.Operations(authorize)` returns `outbox.list`, `outbox.retry` and `outbox.cancel` for `api.Operations` and `mcp.New`, so people and agents can see held and failed work and act on it; each calls your `authorize` first, and a nil one panics. List shows held and failed items first and never returns payloads; retry sends a held or failed item once, now, under the same lease as a pass, and a failure ends it as `failed` or `held` without another backoff run, and a retry cut off by a crash is `held` once its lease runs out; cancel stops a queued, held or failed item. `outbox.Mail(box, sender)` registers a ready-made `mail` kind for `outbox.Message{To, Subject, Body}`: a rate limit retries after a minute, a cap, pause or unavailable mailer pauses the kind for 15 minutes, a refusal fails the item, and a send that may have gone out is held. The new outbox guide explains when to use it instead of `jobs` and how to wire it in.

**Added: `mail.ErrMaybeSent`.** Both mail transports return it, wrapped with the cause, when a failed send may nevertheless have been delivered: the submit transport after the request was written or when a 200's answer cannot be read, SMTP when the end of DATA gets no answer. If the relay replies with an error code there, such as `451`, the sender returns it as is, so the send is retried. An SMTP `QUIT` failure after the relay's `250` is no longer an error.

**Added: `carlos.PushNextDue`.** `PushNextDue(ctx, t)` tells the platform when the instance next has work (`PUT /next-due` on the control socket; the zero time means nothing is due), so a hibernating instance wakes for it. It refuses a time past `MaxAhead` without dialling. `carlos.ErrNoNextDuePush` means the platform predates the verb.

**Added: `Options.NextDueChanged` and `rastrillo.EarliestDue`.** Send on `NextDueChanged` when `NextDue`'s answer may have changed, or pass an outbox's `Changed()`. On CARLOS, `Serve` then pushes `NextDue`'s answer to the platform: at start, after each signal, and once more at shutdown, after `Background` has stopped and before the database closes, so the last push includes what the final sends settled. It skips a value the platform already has, stops for good when the platform predates the push, and logs other failures and tries again on the next signal. `Serve` and `Handler` refuse `NextDueChanged` without `NextDue`. `EarliestDue(box.NextDue, reminders.Next)` combines several next due times into one `NextDue`.

## v0.53.0

**Upgrade: run `rastrillo doctor -fix` after `go get`, or pages are unstyled.** Rastrillo now uses Fiesta 2.0.0. Fiesta 2 replaces `tokens.css` with `core.css` and `extras.css`, and `shell.css` with one file for each shell. Pages are unstyled between `go get` and `doctor -fix`. Upgrade in this order:

1. `go get amadan.net/rastrillo/rastrillo@v0.53.0`
2. `go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@v0.53.0`. `doctor -fix` refuses to run when the CLI's version is not your app's.
3. `rastrillo doctor -fix`
4. If your app has compiled templates, `rastrillo generate`. Until you run it, `rastrillo generate --check` fails.
5. Open a page in each shell your app uses at 390px wide, and check the account menu, a row's menu and the way back to the index.

`TestVendoredAssetsMatchTheLibrary` fails until step 3. In an app made before this release, its message may say to add the missing file to `vendoredIsMine`. Run `rastrillo doctor -fix` instead.

`doctor -fix` makes the whole upgrade as one change. If any part fails, it puts every file back as it was. It:

- writes `core.css`, `extras.css`, `shell-console.css`, `shell-sidebar.css` and `shell-topbar.css` into `static/` and re-copies other vendored files that changed; every app gets all three shell files and can delete a shell file no page links to if it adds the file's name to `vendoredIsMine` in `vendored_test.go`;
- removes `static/tokens.css` and `static/shell.css` only if each is an unchanged copy written by a Rastrillo release and no template links it. It keeps a changed copy, a copy recorded in `vendoredIsMine`, or a copy it could not read. It prints a line explaining why;
- updates every app template (`.html`, `.htm`, `.gohtml`, `.tmpl`) with the scaffold's `shell.css` link line, deleting that line and its scaffold comment, and adding the scaffold's `pageComponentStylesheets` line after the theme's link if missing;
- edits the scaffold's tests so the lines that name `tokens.css` name `core.css`.

It edits a line only when it matches the scaffold's line, allowing for whitespace. An unrecognised line stays as it is. `doctor` prints the file, the line and what to change. This can be a link to `shell.css` or `tokens.css` in another form or template, a layout where `doctor` cannot tell where the `pageComponentStylesheets` line goes, or a test line that names `tokens.css`. Read the diff before you commit it. If restoring a file fails or the run is killed, the original remains beside it in a hidden file such as `.tokens.css.old-1234`. The next `rastrillo doctor` lists those files. Check them, then delete them.

**Upgrade: a shell layout rendered outside `ui.Pages` binds its own shell stylesheet.** If your app renders a topbar, sidebar or console layout through its own template tree with `ui.Funcs`, the default `pageComponentStylesheets` now links `extras.css` and `data.css` but no shell file, so the shell is unstyled. Bind your own `pageComponentStylesheets` that returns `extras.css`, `static/shell-<kind>.css` and `data.css`, in that order, linked after the theme. Apps made with `rastrillo new` render through `ui.Pages` and need nothing.

### Added: Fiesta 2.0.0

Rastrillo now uses Fiesta 2.0.0. Fiesta splits its stylesheet into tiers: `core.css` for what every page has, `extras.css` for what fewer pages use (menus, pickers, pagination, the modal and others), and one file for each shell. A page still links one stylesheet URL. It carries the `core.css` and `extras.css` rules the page shows, and its shell's rules, sliced as `tokens.css` was. Pages in the topbar, sidebar and console shells are a little lighter: a sidebar list page loads 16,223 bytes of framework CSS and JS, gzipped, down from 16,436.

Fiesta 2 styles markup in the attribute spelling only, such as `rst-btn="primary"`, apart from seven utility classes such as `rst-sr-only`. Markup in the class spelling is unstyled. Rastrillo's partials and layouts already wrote only attributes, so they look the same. If your own templates still use the class spelling, run `rastrillo markup --fix` before step 3.

On a phone, the shells now slide only between an index and its pages: by a link, the back control or the browser's Back. Every other navigation is instant, and nothing cross-fades.

### Changed: Go API

- `ui.TokensCSS()` is gone. `ui.CoreCSS()` and `ui.ExtrasCSS()` return Fiesta's two files. If you serve them yourself, serve `core.css` before `extras.css`.
- `ui.ShellCSS()` is now `ui.ShellCSS(kind)`. It returns one shell's whole file, and false for a kind that is not a shell. `ui.ShellNames()` lists the kinds.
- `ui.VendoredAssets` and `ui.VendoredNames` list the new files in place of `tokens.css` and `shell.css`.
- `Assets.StylesheetWith(name, also, hooks)` is new: `Stylesheet` with more files joined to the slice under one URL. `ui.Pages` uses it to put a page's shell rules in its `core.css` slice.

## v0.52.1

### Security advisory

v0.52.1 brings the fixes for the 51 findings of Rastrillo's December 2026 security review, the same ones v0.55.0 fixes, to apps that stay on Fiesta 1. The review was a three-model review (Fable, Astra and GLM-5.3) of the library, of twelve apps built with it, and of its skill and docs. Two findings are high, 31 medium and 18 low; none is critical.

- **Affected:** `amadan.net/rastrillo/rastrillo` v0.54.0 and earlier, v0.52.0 included, and apps made by `rastrillo new` at those versions.
- **Fixed in:** v0.52.1 for apps on Fiesta 1, and v0.55.0. Upgrade with the steps that follow.
- **High, F029:** a visitor who had not signed in could read, create, change and delete the records of a generated resource with no owner scope, mounted as the manifest guide showed.
- **High, F075:** Anyone holding an `S3.PresignPut` URL could replace any stored blob's bytes, including with a page that runs script. If you used `PresignPut`, follow step 9 after upgrading to address existing URLs and check stored objects.

The full advisory, with each finding's impact, fix and upgrade action, and the review's scope and limits: [docs/security-reviews/2026-12.md](https://github.com/rastrilloorg/rastrillo/blob/v0.52.1/docs/security-reviews/2026-12.md). [docs/security-reviews/2026-12-v0.52.1.md](https://github.com/rastrilloorg/rastrillo/blob/v0.52.1/docs/security-reviews/2026-12-v0.52.1.md) lists where each fix is on this line.

This release is based on v0.52.0 and adds the security fixes and OAuth device flow for apps that stay on Fiesta 1. It does not include the Fiesta 2 upgrade from v0.53.0 or the outbox from v0.54.0.

### Upgrading and what changed

Several fixes change behaviour or need a change in your app; they come first. Do steps 1 to 4, then follow every later step that applies to your app.

1. `go get amadan.net/rastrillo/rastrillo@v0.52.1` and `go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@v0.52.1`.
2. If the app's `api_test.go` mints its test session in `signedInTokenPage` with no `AuthTime`, add `AuthTime: time.Now()` there and import `time`. That test now needs a sign-in time.
3. If the app has generated code (`gen/`), `rastrillo generate`. Until you run it, the app does not build.
4. `rastrillo security -init`, to start the app's review log.
5. With OAuth: wire `apitoken.Config.End` and `Connected`, and rename `oauth.Config.Hops` to `TrustedProxyHops`.
6. With a Microsoft `oidc` connection: set `AllowedDomains`, or release Entra's `xms_edov` claim.
7. Off CARLOS behind a proxy of your own: set `TrustedProxyHops` in `auth.Config` and `signin.Config`, and `live.Config.Viewer`.
8. With an SMTP relay on another host that offers no STARTTLS: give it TLS, or set `<APP>_SMTP_PLAINTEXT=1`.
9. With `S3.PresignPut`: move to `PresignUpload` and `CommitUpload`, wait out the longest TTL you gave `PresignPut` or rotate the bucket's credentials, and check that stored objects hold the bytes their keys name.

**Upgrade: run `rastrillo generate`; a visitor who has not signed in can no longer use a resource with no owner scope.** `op.DefaultPolicy` now refuses an anonymous caller every operation, reads included, on a resource with no owner scope. The app itself (the zero `Actor`) and signed-in people keep access, and tokens stay refused as before. A visitor request to such a resource now gets 403, whether the page is generated or calls `op.Check`. Protect the route with sign-in, permit it in `Authorize`, or wrap the policy in the new `op.PublicReads(policy, resources...)`. The wrapper lets page callers read the named resources and sends other requests to `policy`; if `policy` is nil, it uses `DefaultPolicy`. `sessions.ActorFrom` is removed, so a `gen/router.go` generated before this release does not build until you run `rastrillo generate`; `make ci`'s `generate --check` flags it too. Code that called it uses `sessions.PageActor(request, rastrillo.Actor{})` or `sessions.Current`. A visitor is now `rastrillo.Actor{Anonymous: true}`, not the zero `Actor`, and `Actor.String()` writes `anonymous` for it, so audit entries for visitors read `anonymous`, not `app`. A hand-written `action.Routes` handler that tests `actor == rastrillo.Actor{}` for "not signed in" must test `actor.Anonymous`. A stamped or factory actor that names nobody no longer overrides the session. New apps' `api.go` lets only the people listed in `<APP>_ADMINS` (comma-separated) use a resource with no scope; set it when you deploy. Existing apps keep their own `authorize`, where any signed-in person still passes `DefaultPolicy` on an unscoped resource: add a role check like the scaffold's if only admins should. The manifest guide now mounts generated screens behind the session guard, and sends an app without sign-in to add it first.

**Upgrade: `S3.PresignPut` is replaced by `PresignUpload` and `CommitUpload`, and presigned GETs download.** `PresignUpload(size, ttl)` signs a PUT of exactly `size` bytes to a staging key under `<prefix>uploads/` and returns an `Upload{ID, URL, Size}`; it refuses a size over the store's `MaxSize` with `ErrTooLarge`. Keep the `Upload` with the person it was made for. After the client's PUT, `CommitUpload(ctx, upload, contentType)` reads the staged bytes, stores them with `Put` under their own hash, deletes the staged object and returns the `Ref`. It returns `ErrNotFound` when nothing is staged or the upload was already committed (a plain error instead when the credentials lack `s3:ListBucket`, since S3 then answers 403), and the new `ErrUploadSize` when the staged bytes are not `Size` long. A commit copies the bytes from the bucket through the app and back once, and needs the temporary disk `Put` uses. Code that called `PresignPut` no longer compiles. Addresses `PresignPut` signed before the upgrade stay valid until they expire: wait out the longest TTL you gave it, or rotate the bucket's credentials. If you used `PresignPut`, check that every object under your prefix hashes to its key, and quarantine any that does not; [the blobs reference](/docs/reference/blobs) says how. Add a lifecycle rule that expires `<prefix>uploads/`, once you have checked nothing else is stored there. `PresignGet` now signs `response-content-disposition=attachment`, so a presigned GET opened as a page downloads instead of showing, whatever type the object was stored with; `<img>`, `<video>` and `<audio>` still show it. Check that your S3 backend honours that override, on ranged (206) answers as well as whole ones.

**Upgrade: a session is recent only by its `AuthTime`.** `sessions.Fresh`, and so `sessions.RequireFresh`, `auth.RequireFreshSession` and OAuth approval, no longer fall back to the time the session row was made. A zero `AuthTime`, oidc's mark for an unknown sign-in time, or a time in the future is never recent. A session from a passkey that did not verify the person's identity (`passkey.MethodUnverified`) is not recent, however new, and nor is one where such a passkey finished a Keymail or OpenID sign-in at the second-factor gate. It proves that the person holds the key, not who they are, so they must prove their identity another way, such as with an emailed link, which the step-up now offers. Every Rastrillo way in records `AuthTime`. If your own sign-in code calls `SignIn` or `Mint`, set `AuthTime: time.Now()` when the credential checks out, or every freshness gate refuses the session and sends the person back through that same code. The scaffold's `api_test.go` mints a session with no `AuthTime` behind `RequireFresh` and fails after upgrading: add `AuthTime: time.Now()` to that session in `signedInTokenPage`, and import `time`. On this line `rastrillo doctor -fix` does not make that edit; v0.55.0's does. Sessions minted before the upgrade without `AuthTime` are asked to sign in again at the next freshness gate. A Keymail sign-in whose server reports no `auth_time` now has no `AuthTime` either, so freshness gates and OAuth approval send that person to sign in by emailed link (`force=1`). New `sessions.StepUp(sess)` returns the query a freshness gate adds to the sign-in address, and `sessions.ReauthByLink(sess)` says when only a link can prove a time.

**Upgrade: an `apitoken` store with `Grant` needs `End` and `Connected`.** Wire them to the `oauth` server beside `Grant`: `End: func(ctx context.Context, subject string, agent apitoken.AgentName) error { return server.EndAgent(ctx, subject, agent) }` and `Connected: func(ctx context.Context, subject string) ([]string, error) { return server.ConnectedAgents(ctx, subject) }`. `apitoken.New` refuses `Grant` without both. The agent is an `apitoken.AgentName` (`apitoken.AllAgents` for every connection), so wiring written for a connection ID does not compile. `RevokeAll` and `RevokeAgent`, and so the token page's revoke buttons, now end the person's OAuth connections, those for that agent or all of them, as well as revoking their tokens; a connection approved but not yet exchanged for its first token ends too, and one that fails to end does not stop the rest. The token page now offers a revoke button for each connected agent, even when the person has no personal token.

**Upgrade: a Microsoft `oidc` connection needs `AllowedDomains` or Entra's `xms_edov` claim.** Entra's tokens do not say whether an address is verified. `Admitted` now refuses an address whose verification the token does not state unless its domain is one of `Connection.AllowedDomains` (exact, case-insensitive, no subdomains), or the new `Identity.DomainVerified` is `Asserted`. Set `AllowedDomains` on each Microsoft connection to the tenant's verified domains, or release the `xms_edov` optional claim from the app registration, which fills `DomainVerified` for an address from `email`. Until you do, every Microsoft sign-in is refused. `DomainVerified` admits; it never sets `AddressVerified`. Key `Admit` on `(Issuer, Subject)`, and never link a new pair to an existing account by address: link only a pair the operator provisioned, or one the person confirms while signed in another way.

**Upgrade: `oauth.Config.Hops` is now `TrustedProxyHops`, a `*int`.** It works as `auth`'s does: nil means 1 on CARLOS and 0 elsewhere, so on CARLOS the registration limit and the device flow's code requests now count each visitor instead of the edge. Behind a proxy of your own, pass the value you give `auth`. A registration whose body is not valid metadata, or a device request whose form cannot be read, no longer counts toward the limit.

**Added: `<APP>_TRUSTED_PROXY_HOPS` in new apps with sign-in.** A new app's `auth.go` reads it and gives the number to `auth.Config` and `signin.Config` as `TrustedProxyHops`, and to its live hub as `Viewer`, so behind a proxy of your own, each visitor has their own sign-in budget and share of live streams. Unset keeps the old behaviour: 1 hop on CARLOS, 0 elsewhere. A value that is not a whole number of zero or more is logged and ignored. Existing apps behind their own proxy should set `TrustedProxyHops` to the same number in both configs, and `live.Config.Viewer` to `live.ViewerByAddress` with that number; Hosting elsewhere says how.

**Upgrade: new apps no longer sign in with an authenticator code alone, and `signin.New` refuses that way on an instance key made up per run.** The scaffold's `newSignins` now turns on `signin.Passkey | signin.Passphrase`; an authenticator app still works as a second factor. Existing apps keep the ways their `auth.go` names; to match new apps, take `signin.Authenticator` out of `newSignins`. Signing in with a code alone is now an opt-in, and the sign-in guide says what it risks. New `signin.Config.EphemeralKey` says the instance key was made up for this run; with it set, `signin.New` refuses `signin.Authenticator` and names `<APP>_INSTANCE_KEY` as the setting to add, since every enrolled authenticator would stop working at the next start. New apps pass it. Without the authenticator way, a made-up key is still accepted.

**Upgrade: mail refuses to send in the clear to a relay on another host.** An SMTP relay that is not `localhost` or a loopback address must offer STARTTLS, or the send fails. If you trust the network between the app and the relay, set `<APP>_SMTP_PLAINTEXT=1`, which `mail.FromEnv` and `FromCarlos` read. CARLOS's own mail, relays you sign in to (which already needed TLS) and relays on loopback are unaffected. `mail.SMTP` has no opt-out.

**Upgrade: the scheme and locale switchers read a small form, and wait 10 seconds for it.** `POST /_theme` and `POST /_locale` accept only `application/x-www-form-urlencoded` (415 otherwise) and at most 4 KiB (413), and a form that has not arrived within 10 seconds gets 400. The framework's own switcher partials already post that way.

**Upgrade: `db.Open` and `eventlog.Open` refuse a database that does not store text as UTF-8.** UTF-8 is SQLite's default, and `db.Open` has always created UTF-8 databases, so a UTF-16 file was made by something else. Keep such a file and open an issue. Do not convert it with `.dump` or `.recover`, which cut text at its first NUL. The db reference's "A UTF-16 database" section says more.

**Upgrade: `rastrillo dev` serves on 127.0.0.1:8080, and logged mail shows its text only under `rastrillo dev` on loopback.** With no SMTP relay configured, `mail.Logged` (what `mail.FromEnv` and `auth` fall back to) prints a message's text, and a list message's unsubscribe address, only while the app runs under `rastrillo dev`, which sets `RASTRILLO_DEV=1`, and listens on loopback addresses alone. Anywhere else it logs `(not shown: …)`, including a live app on 127.0.0.1 behind its own proxy, and once a process listens anywhere but loopback it withholds for good. `rastrillo.Serve` tells `mail` where it listens through the new `mail.ListeningOn`; an app that serves some other way shows nothing until it calls that. A deployed app with no relay therefore no longer prints sign-in links: configure SMTP. So that local sign-in keeps working, `rastrillo dev` now passes `-addr 127.0.0.1:8080` to the app unless `-addr`, `-socket` or `$PORT` says otherwise. To reach a dev server from another device, give the app an address after `--`, such as `rastrillo dev -- -addr 192.0.2.10:8080`; links are then withheld.

**Upgrade: live streams are limited per viewer.** `live.Config.MaxStreamsPerViewer` caps one viewer's open streams (default 32, or half of `MaxStreams` when that is smaller); past it a stream answers 429. `Config.Viewer` says who the viewer is. The default is the client's address, trusting one hop on CARLOS and none elsewhere, with IPv6 grouped by /64. Off CARLOS behind a proxy of your own, every visitor has the proxy's address and shares 32 streams until you set `Viewer: live.ViewerByAddress(1)`, or the number of proxies you run.

**Upgrade: a `blobs` store refuses an upload over 32 MiB.** `Put` returns the new `ErrTooLarge` past `blobs.MaxSize` (32 MiB); set `S3Config.MaxSize` to allow more on S3. `Inline` and `Sealed` stores cap too (`Sealed` takes 28 bytes less plaintext). `S3` and `Dir` stores now spool an upload to a temporary file while hashing it instead of holding it in memory, so `S3.Put` needs a writable temporary directory.

**Added: `blobs.Serve`. Serve uploads with it.** `blobs.Serve(response, request, store, ref)` answers with the blob. An image, plain text, audio or video is served inline as itself when its first bytes are that type; anything else, PDF included, is served as `application/octet-stream` and a download. Every answer carries `nosniff` and a sandboxing Content-Security-Policy. An app that serves blobs with `Get` and `ref.ContentType` should move to `Serve`. AVIF, and MP3 without an ID3 tag, download, because Go cannot recognise their bytes. `Put` now records one spelling of a type: lower case, `charset` the only parameter, `application/octet-stream` when it cannot be parsed. An S3 `Put` no longer overwrites a stored object: it sends `If-None-Match: *`, and when the object exists, reads it back and replaces it only if its bytes or label are wrong, so a duplicate upload may cost one GET. It labels an object with its type only when `Serve` would show it, so a presigned GET of any other file downloads. Identical uploads share one blob: delete a hash only when no other row holds it, under a lock that also covers inserts (the blobs reference says how).

**Changed: the API gate reads a request's body before the handler runs, then checks the credential again.** After `Verify`, the gate reads the whole body (up to `MaxBody`), then calls `Recheck`, or `Verify` again for a verifier that is not a `Rechecker`, compares the holder, and on the tree runs `Admit` again. A refusal is the gate's own 401, 403 or 503 and no handler runs, on the JSON door and MCP alike. Otherwise the handler, `op.Check` and MCP's calls run as the fresh actor, and read the body from memory, so each request holds up to `MaxBody` in memory before its handler runs. The gate holds the cap itself on the bytes it reads, whatever a `Before` middleware did to the body, and answers a body over it with 413, before a handler's own 415 check. A body that is cut off is answered with 422, never handed to a handler. Only `http.NoBody` skips the check; an HTTP/2 stream can say its length is 0 and stay open. This costs one more `Recheck` (or `Verify`) for each request with a body.

**Upgrade: `make release` in new apps reads the version as a value, and refuses one with other characters.** The scaffold's Makefile hands `VERSION` to `release` and `version-check` through the environment, and the recipes read `"$$VERSION"`. `version-check` refuses a version with anything but letters, digits and `. _ + -`, so `make release VERSION=release/1` now stops. If your app's `release` target reads `$(VERSION)`, copy the `VERSION` lines and the `release` and `version-check` targets from a new app's Makefile; the README's release section shows them.

**Changed: Rastrillo's releases check their binaries against the signed tag's source.** `make release TAG=` refuses a tag that is not a version (`v1.2.3`, `v1.2.3-rc.1`), checks that the tag's signature names that tag, and, through the new `hack/modsum`, refuses a binary whose module hash, `go.mod` or dependencies differ from the signed commit's. Copying a release from one forge to the other checks the signature and each platform's binary before anything is unpacked or uploaded. The published files are made as before.

**Changed: one guess budget per account for every authenticator code.** `totp` keeps a budget per account in the new `totp_guesses` table (migration `totp/0002_guesses`, applied at start): five guesses, then one more every 20 minutes. A right code costs nothing, the budget never locks anyone out, and the emailed link never touches it. Every check of an authenticator code draws on it: the second-factor sign-in, `StepUp` (which loses its own 10-per-15-minutes limit), `Check`, and the new `CheckAs(account, subject, code)`; each returns the new `ErrSlowed` when no guess is due, and confirm pages get `?totp=wait` (say something like "Too many tries. Wait a few minutes and try again."). signin's code door draws on the same budget, so after five wrong codes the next one waits 20 minutes, where before the account paused for 15; passphrases keep that pause. `secondfactor.Gate.Guess` spends one of a half-session's five attempts before the proof is checked, and gives it back when the check fails with an error; totp and the recovery form use it, and `Complete` refuses an expired half-session. `Strike` stays for other factors. `Handlers.Sweep`, which `Signins.Sweep` calls, forgets full budgets.

**Changed: adding a passkey and enrolling with the vault need a recent sign-in.** `passkey.Config.RegisterWithin` (default 10 minutes): `RegisterBegin` and `RegisterFinish` answer 401 `re-authentication required` for an older session, or for one from a passkey without user verification. Mount your add-passkey page behind `RequireFresh` with the same age, so people confirm before they press. signin's own add page already worked this way. A passkey can no longer confirm a sign-in that a passkey started; that answers 400. `vault.Handoff.EnrolWithin` (default 10 minutes) refuses `Enrol` from an older session with 403. The token `Enrol` hands out is now a copy of the session, made with the new `sessions.MintFor`: it has the session's method and sign-in time, expires no later, and ends when the session signs out, rotates or is revoked. That adds a `parent_hash` column to `sessions` (migration `sessions/0002_parent`, applied at start).

**Changed: sign-in forms read at most 64 KiB.** `auth`'s form handlers (`Begin`, the link's `Verify`, sign-out, sign-out everywhere and `Forget`), signin's doors and `password`'s sign-in and sign-up read at most 64 KiB of a body; a longer one reads as a malformed form. The vault's `Restore` reads at most 16 KiB.

**Fixed: signin's sweep clears abandoned passkey challenges.** `Signins.Sweep` now runs `passkey.Sweep` too when passkeys are on, so the scaffold's sweep loop clears them with no change. If you mount `passkey`'s discover pair yourself, call `passkey.Sweep` from your sweep.

**Changed: the API tree runs the policy before a route's `Handle`.** It calls `op.Check` with the route's operation and `Config.Authorize` first, and answers its refusal, so a hand-written `api.Route` no longer has to call `op.Check` itself. Generated routes and `api.Operations` already checked first; they now check twice.

**Changed: an OAuth registration's redirect addresses may total 4,096 bytes.** `POST /oauth/register` refuses more with `invalid_redirect_uri`.

**Added: `auth.Allowed`, so suspending someone can stop their API tokens.** In records mode, suspending a person stops their sign-in and cookies, but not tokens, until you wire this. Set `apitoken.Config.Allowed` to `auth`'s `Allowed`, and call it from `oauth.Config.Allowed`: it refuses a suspended or unknown user in records mode, and allows everyone with a database.

**Changed: a live fragment sends only regions the page shows.** `live.Render` (and so `ui.Pages.Render`) runs the page's entry template and sends each requested region as the element with that id in the page, so a region the page does not show is never sent, and one the page skips never runs. A region whose root element lacks an `id` equal to its name is not sent; live.js already needed that id. When the page shows none of the requested regions, a GET gets 204 and `Rastrillo-Location`, so live.js reloads the page, and a form gets the whole page with its status. A page nested deeper than 512 elements is answered the same way. `ExecuteRegions`, `WriteRegions` and `Pages.WriteRegions` still render a region alone; their documentation says so.

**Changed: `Assets.Handler` answers 404 for a path with a `..` element.** It splits on `/` and `\` and refuses before cleaning the path, so it stays inside an embedded file system such as the scaffold's. An `os.DirFS` still follows symbolic links, so a link under `static/` serves its target.

**Changed: `eventlog.EventsByPrefix` matches the prefix byte for byte.** Case counts, and `%` or `_` in a stream name is only itself. Generated stores use lowercase prefixes and are unaffected; hand-written code that relied on a case-insensitive prefix now gets only streams with the exact case.

**Added: `rastrillo security` and a security review log.** New apps have `.rastrillo/security-reviews.txt`, one line per review. `rastrillo security [--strict] [--init] [dir]` prints whether a review is due: none is recorded, the last full one is 90 days old or more, or the app now requires a different minor version of Rastrillo than the one reviewed. It also prints the last full review's date, version and open findings. `--strict` exits 1 when a review is due; `--init` writes the log for an app made before this release. `make ci` in new apps runs it through a `make security` target that never fails the gate, and `rastrillo doctor` ends its report with the same line. New apps' AGENTS.md (README for bare apps) tells an agent to run `make security` at the start of a session and offer a review when one is due. In an existing app, run `rastrillo security -init`, and copy the `security` target and its place in `ci` from a new app's Makefile.

**Added: `skill/security.md`.** It says when an app needs a review and how to record one, and gives the brief for a capable model from a different provider to review the app against: data scoped to its owner, every operation through `op.Check` and its policy, pages and forms inside `csrf.Protect`, no long-lived credential in a URL, bounded and type-checked uploads, parameterised SQL, no `template.HTML` from input, outbound fetches through the guarded fetcher, and limits on work anyone can trigger. SKILL.md tells agents to check at the start of a session. The data, forms, API, live, MCP and sign-in topics now carry what the review taught: shared rows checked inside the write, upload quotas per owner, blob deletes only under a lock, and budgets for public forms.

**Added: the `ratelimit` package, a budget for public forms.** `ratelimit.Schema` adds the `ratelimit_hits` table; merge it into `BootSchema`. `ratelimit.New(db, window)` builds a `Limiter`, and `Limiter.Take(ctx, now, budgets...)` counts one request against every `Budget{Key, Limit}`, or, when any is spent, counts nothing and returns false, in one transaction, so parallel requests cannot all get in. Give a form anyone can post to one budget per visitor (`"ip:"` and the visitor's address) and one per target (`"team:"` and its id), and sweep from the app's sweep loop. Each count is deleted when its own window ends, so sweeping any one limiter is enough, and an hourly sweep leaves a daily budget whole. It counts with the same code as `signin`'s sign-in limit, which now lives in one place.

**Added: `clientip.Hops`.** It turns a `TrustedProxyHops` setting into the count `clientip.From` takes, the way `auth`, `signin` and `oauth` do (nil is 1 on CARLOS, 0 elsewhere), so an app's own limits count the same visitor as sign-in.

**Added: a daily vulnerability check, and a review cadence for Rastrillo itself.** Rastrillo's CI runs `make govulncheck` every day, not only when a commit is pushed. CONTRIBUTING now has Rastrillo reviewed by three models from different providers every quarter, keeps findings private until they are fixed, and ships high and critical fixes in a release with an advisory.

**Added: the OAuth device flow (RFC 8628), off by default.** With `oauth.Config.Devices`, an agent that is not the person's browser can connect: it posts to `/oauth/device_authorization` for a device code and an eight-letter user code, the person types the code at `/oauth/device` (or opens `verification_uri_complete`) and approves it on the same approval page, and the agent polls `/oauth/token` with the `urn:ietf:params:oauth:grant-type:device_code` grant. A device code gives tokens once; asking again ends the connection. The server metadata gains `device_authorization_endpoint`, and registration takes the device grant with no `redirect_uris`. `Routes` adds three routes, two of them `Browser`. `Page` gains the kinds `"device"` and `"approved"` and the fields `Device` and `UserCode`: an app that turns devices on must draw them. Migration `oauth/0002_devices` adds the `oauth_devices` table and `oauth_pending.device`, and runs whether or not devices are on. `Store` gains `SaveDevice`, `DeviceByUser`, `AnswerDevice` and `PollDevice`, so another `Store` implementation must add them.

## v0.52.0

**Upgrade order: sites first, then the root sends plans.** A roster snapshot can now carry the account's plan, when it last lapsed and when the plan stops granting. A receiver older than this release refuses a snapshot that sets any of these fields. Release this version, upgrade every instance, and only then let the root put these fields in snapshots. A snapshot with all three fields zero has the same bytes as before, so older sites still accept it.

**Added: the roster carries the account's plan.** `roster.Snapshot` gains `Plan`, `LapsedAt` and `PlanUntil`. The receiver stores them with the sequence. A newer snapshot without these fields clears their stored values. Read the current plan with `Receiver.Plan`, or use `roster.StoredPlan` to read the same row without a receiver. Set `Config.OnPlan` to run code when an applied snapshot changes the stored plan name, lapse time or deadline. The hook takes no arguments because calls can run out of order. An empty `Plan` with zero `LapsedAt` and `PlanUntil` means no plan is stored; your app can treat that as its free plan. Enforce `Plan.Effective(now)`: at or after `Until`, it returns no plan, so a roster that never arrives cannot keep a plan granting. The new migrations add three columns to `roster_state`. They run at boot wherever `roster.Schema` is merged into `BootSchema`. `handofftest.Root.RosterPlan` signs a snapshot with a plan for your tests.

**Added: the sign-in screen can remember Google.** `lastsignin.ProviderGoogle` joins `ProviderOficina` as a supported provider for remembered sign-ins. Previously, `Remember` silently discarded Google records and `?way=google` was ignored. Set `Provider: lastsignin.ProviderGoogle` on your `auth.FederatedDoor`. When your Google sign-in creates its session, call `RememberJar().EndAttempt(w)`, then `RememberJar().Remember(w, lastsignin.Record{Method: lastsignin.MethodFederated, Provider: lastsignin.ProviderGoogle, Address: address})`, before writing the response. `EndAttempt` clears an address typed earlier in that browser, so the email field does not show it again. On its next sign-in visit, that browser gets Google's button alone. If you roll back to an older Rastrillo build, it treats the remembered Google record as invalid and clears it.

**Added: an instance can ask the root for a recent sign-in.** Send the person to `handoff.EnterPath` with `max_age`, in seconds: `/_carlos/enter?next=/export&max_age=600`. `Enter` passes `max_age` to the root's `/assert` when it contains digits and is not zero. Values over 86400 are sent as 86400. Empty values, zero, signs, decimal points, and letters are ignored. A root that supports `max_age` can force a fresh sign-in if its session's sign-in is older; plaza treats values under 60 as 60. The assertion already carries `auth_time`, and `Consume` already sets the session's `AuthTime` from it, so `sessions.Fresh` uses the root's sign-in time. A root that ignores `max_age` can still sign the person in with an older `AuthTime`. The wire format does not change. `handofftest.Root.AssertAt` signs an assertion with the `auth_time` you give it and ignores `max_age`.

**Fixed: a reused roster sequence no longer changes the custom origin.** A snapshot with the same sequence as the stored one still updates the members, but keeps the stored origin and plan and calls neither hook.

**Fixed: `field-check` honours `Required`.** The partial dropped the key without a word, so a box that had to be ticked before a form could go, such as an acknowledgement, let the form go unticked. `Required` now puts `required` on the checkbox, and the browser refuses the submission with or without scripts. Your handler still has to refuse an unticked box, because a request need not come from the form.

## v0.51.0

**Upgrade: add one line to your layout so data tables and charts are styled.** The five shell layouts now link Fiesta's `data.css` on a page that shows a data table or a chart, with `{{range pageComponentStylesheets}}<link rel="stylesheet" href="{{path $ .}}">{{end}}` after the theme's link. An app made with `rastrillo new` has its own copy of its layout. Add the line to it before you use the new partials below, or they are unstyled. Then run `rastrillo doctor -fix` to copy `data.css` into `static/`. Until the file is there, no page links it. `rastrillo doctor` names a layout without the line when one of your pages shows a table or a chart.

**Added: a data table and three charts.** `data-table` is a table of figures in a card. On a phone, scroll the card sideways to see every column. Row headers stay in view. Mark number columns with `Num`, link a column's head to sort by it, and add a row of totals with `Foot`. `chart-bar` draws values of zero or more as a table with a name, bar and value in each row. `chart-line` draws one series over evenly spaced points, with an optional goal line, and puts every value in a table under the plot. `sparkline` is a small line beside a caption you write. The charts are SVG drawn on the server, with no script, so a strict Content Security Policy does not block them. Pass numbers, not formatted text. The partials format each number for the page's language and round it only when you set `Places`. A missing value reads "No data" and is never drawn as 0. Each partial takes a dict, or a `chart.Table`, `chart.Bars`, `chart.Line` or `chart.Spark` from the new `chart` package as `Chart`. See Tables and charts in the templates guide.

A page that shows none of them does not load `data.css`. A page that shows one links only the part of `data.css` it needs. That keeps pages in the column and stage shells within the 16 kB first-load budget. In the column shell, a list with a 25-row table weighs 12.9 kB, and a dashboard with two stats, a line and bars weighs 13.1 kB. In the topbar, sidebar and console shells, such a page is allowed its `data.css` slice on top of 16 kB. `perftest.FirstLoad` now weighs the slice, and fails a page whose slice misses a table or chart hook it shows, or that shows one and links no `data.css`. A live page that links `data.css` is allowed 2,000 bytes more; one that does not keeps its 34,700-byte budget.

### Added: Fiesta 1.10.0

Rastrillo now uses Fiesta 1.10.0. This release adds `data.css` and includes Fiesta 1.9.0's changes: an empty state has no dashed border, a card placed directly in a page has 16px of space above and below it, a disabled pagination step has no border, and a destructive menu item uses the danger colour. Apps that keep their own `tokens.css` get these changes with `rastrillo doctor -fix`.

The API token list keeps Fiesta 1.8's markup for now. Fiesta 1.9 adds table roles to it for screen readers, which need three new strings; they will come in a later release.

## v0.50.0

**Upgrade: the newer `golang.org/x` modules this release needs can break code that uses them directly.** Upgrading Rastrillo raises `x/crypto` to v0.59.0 and `x/net` to v0.63.0 in your app. `x/crypto` v0.59.0 removes `openpgp` and its subpackages, and no longer parses DSA SSH keys. In `x/net`, `quic.ApplicationError` is now `ConnectionCloseError`, `StreamErrorCode` is now `StreamError`, and several stream methods now return errors. Before upgrading, replace OpenPGP with a maintained package, stop parsing DSA SSH keys, and update any code that uses the renamed `quic` types or changed stream methods.

**Fixed: templates compile on Go 1.27.** On Go 1.27, `rastrillo new` scaffolded the app but printed `templates not compiled … export data version 5 is greater than maximum supported version 4`, and `rastrillo generate` failed with the same error. Rastrillo now requires `golang.org/x/tools` v0.53.0, which reads Go 1.27's export data. Upgrade Rastrillo in your app, install the new `rastrillo` command (`go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@latest`), then run `rastrillo generate`. An older `rastrillo` binary still fails on Go 1.27, whatever your app requires.

**Added: `Options.CSPAllow` adds sources to the content-security policy.** To load images, fonts or scripts from another host, an app used to replace the whole policy with `Options.CSP` and copy two framework style hashes into it. Leaving one out showed pow's hidden trap field on forms and left auth's confirm page unstyled. Now set `CSPAllow: map[string][]string{"img-src": {"https://logos.example.com"}}`, and every other directive keeps what it allowed. It adds to `Options.CSP` too, when you set one. A directive the policy lacks starts with the sources the browser would otherwise use, usually `default-src`'s, so adding `script-src` keeps `'self'`. `Serve` refuses to start on a source that is not a host, scheme, quoted keyword or hash, on a nonce, on a name that is not a directive that takes sources, and on an `Options.CSP` with a comma. The default policy is now exported as `rastrillo.DefaultCSP`.

### Docs

- Connecting claude.ai, ChatGPT, Claude Code or Codex to `/api/v1/mcp` by its address uses OAuth, and OAuth needs sign-in: a signed-in person approves each connection. An app with no sign-in adds it first, with `skill/add-signin.md`, or starts from `rastrillo new --auth=signin`. `skill/mcp.md`, `skill/port.md`, the skill's index and the MCP and `oauth` docs pages now say so. They also say never to put a secret in the MCP URL, even for a connector that cannot send a header. A URL ends up in logs, browser history and `Referer` headers, and you cannot end one person's access without changing it for everyone.
- A new app's `AGENTS.md` says the same under Growing. In an app without sign-in, its sign-in line now points at `skill/add-signin.md`, the steps for adding sign-in to an app that has none. To update an older app, copy the line about claude.ai and ChatGPT from a fresh scaffold.

## v0.49.0

**Upgrade: add a `head-early` block to your own layouts, then put `signin-view-head` in it.** The five ui shell layouts now call a `head-early` block before their stylesheets. If your app keeps its own copy of a layout, add `{{block "head-early" .}}{{end}}` just before its first `<link rel="stylesheet">`. Apps made with `rastrillo new --auth=signin` own a copy at `templates/stage.html`; it does not have this block until you add it. In `templates/signin.html`, change the `signin-view-head` definition from `{{define "head"}}` to `{{define "head-early"}}`. If your app renders `signin` itself, move `signin-head` the same way. Add the block first. A template definition for a block the layout never calls renders nothing.

In v0.48.0, the instructions said to put the script in `head`, after the stylesheets. There it waits for them, so on a slow connection the sign-in card can move once. The script still works in `head`.

**Fixed: proof of work no longer moves the form.** Every pow form showed "If this form doesn't respond, reload the page." under its submit button until `pow.js` loaded and hid it, moving everything below up. On the centred sign-in screen, Continue moved 46px at 320px wide. The words now sit in a live region that only screen readers read. `Form.Script` now loads `pow-hint.js` from `pow.Assets()` before `pow.js`. The words appear on the page only if `pow.js` fails to load or its worker fails. The button shows a spinner while the proof runs. `aria-busy` marks it busy. Under forced colours, the button shows no spinner. If you serve the pow assets yourself, serve `pow-hint.js` beside `pow.js`. If you write the script tag yourself, render `{{.Proof.Script}}` instead. The hidden region uses `rst-sr-only` from `tokens.css`.

**Fixed: a failed passkey sign-in no longer moves the form.** The failure message, such as "No passkey was used. Try again, or use your email.", used to take its own line and move Continue down 28px at 320px wide. It now appears in a note beside the passkey button, without taking up space. When the button comes before the form, as on the returning-passkey and one-way screens, the note opens above the button. It never covers the email field, Continue or Other ways to sign in. Escape or the close button hides it. It also clears when someone tries again or sends the form. Screen readers hear the message as before. This needs Fiesta 1.8.0's `tokens.css`, below.

### Added: Fiesta 1.8.0

Rastrillo pins Fiesta 1.8.0. Its `tokens.css` styles the passkey note. Under reduced motion, a busy button keeps its label still and the spinner takes its place, as it already does with motion. Fiesta 1.8.0 also includes Fiesta 1.7.0's stack changes. The `error-page` partial now writes `rst-error rst-stack` and adds `rst-actions` to the link row, so the stack's table spaces the lines. Apps that vendor `tokens.css` get these changes with `rastrillo doctor -fix`. With an older `tokens.css`, the passkey message still takes its own line and moves the form.

## v0.48.0

**Fixed: malformed passkey registrations could crash the request.** The WebAuthn CBOR reader panicked on some short attestation objects. A body of just 4 bytes was enough. It also accepted a second spelling of the ES256 algorithm and followed nested data without a limit. A 1 MiB body could use 256 MiB of stack space. Any signed-in person could send one of these objects while registering a passkey. The server recovered from each panic, returned a 500 error, and stayed up. The reader now rejects all three cases.

**Fixed: `apitoken.Store.Redact` could log a token's secret.** If one token followed another token's public ID with nothing in between, the second token's secret was not redacted. Both public IDs now stay in the log, and every secret is replaced.

### Changed: `mail.FromEnv` uses CARLOS mail when submission is enabled

When CARLOS sets `CARLOS_MAIL=submit` for an app, `mail.FromEnv` sends
through the platform, as `mail.FromCarlos` does, and needs no SMTP
settings. CARLOS sets this variable only when submission is on (`carlos
email submission on`) and the app's build declares `--mail submit`;
`carlos email enable` alone still delivers SMTP settings, which
`FromEnv` reads as before. New apps use `FromEnv`, so their sign-in
links can go through either the platform or SMTP without code changes.
Without `CARLOS_MAIL=submit`, nothing changes: `FromEnv` uses SMTP
settings from `<prefix>_SMTP_*`, or logs the message. If platform mail
is on but incomplete, `FromEnv` logs a warning and falls back instead of
refusing to start. Use `FromCarlos` to refuse to start.

**Upgrade: put `signin-view-head` in your sign-in page's `head` block so the passkey button stops moving the page.** A small script in `<head>` now shows the button before the page is first drawn. Before, the button appeared after its module loaded and moved the email form's Continue button by about 50px. A tap aimed at Continue could land on the email field. Without this line, the button still works, but appears late and moves Continue. The browser console says what to add. In an app made with `rastrillo new --auth=signin`, add this line to `templates/signin.html`: `{{define "head"}}{{$L := localizer $}}{{template "signin-view-head" (dict "L" $L "View" .View)}}{{end}}`. An app that renders `signin` itself should put `signin-head` there instead, serve `passkey.ProbeJS()`, and set its URL as `auth.PasskeyDoor.ProbeURL`. The `signin` package serves the script and sets the URL for you.

**Fixed: a press on a passkey button before its script loaded did nothing.** The press now starts the passkey prompt when the module is ready. If the person sends the email form or leaves the page first, the press is dropped. No prompt appears later. If the script fails to load because of a network failure or the site's Content Security Policy, pressing the button says passkeys don't work here. On the one-way screen, it then opens the email way. The passkey button on that screen is enabled before the page is first drawn. With JavaScript off, it stays hidden, and the line saying a passkey needs JavaScript remains. The passkey add page's button is also enabled before the page is first drawn.

**Upgrade: rerun `rastrillo generate` if your app has manifest stores.** The generator now writes a `declare.go` in each store package, holding the table's `Declaration`. Declare it on the set that wraps the store's migrations. `generate --check` fails until you rerun `generate`, and your schema test fails until you declare the table. Resource names `declaration` and `declarations` are no longer allowed because the generated package already uses that name.

### Added: table declarations

- `migrate.Set.Declare` records, beside a table's migrations, whose data it holds, how to find a person's rows and how erasure treats them. The core packages declare their own tables, and `eventlog.Schema` carries eventlog's, so an app with mergeable stores needs it in `BootSchema`. `Set.Retire` ends the declaration of a table that another package's migration drops. See [Declaring tables](/docs/audit).
- `audit.CheckSchema(t, set)` fails an app's test for an undeclared table or a declaration that does not fit its table. Boot does not refuse yet: `migrate.Apply` returns the same problems on `Result.Problems`.
- `privacy.Identity` holds every identifier for one person, and `auth.Auth.Identify` builds it.
- `rastrillo audit exemptions` lists each table left out of the audit log or kept on erasure, with its reason.
- There is no audit log, export or erasure in this version. Data outside the database is out of scope.

### Added: fuzz tests for the security packages

- Fuzz tests cover sessions, CSRF, WebAuthn, passkeys, crypto, keyring, TOTP, second factor, grant tokens, API tokens, OAuth, sealed cookies, and the proof-of-work check. Their seed inputs run with every `go test`.

### Added: SBOMs on releases

- Each release now carries a CycloneDX SBOM for each CLI tarball and one for the module, and `checksums.txt` covers them. [Getting started](/docs/getting-started) says how to check a download, and [Writing an addon](/docs/writing-addons) has the recipe for addon releases.

### Added: signed releases

- Releases after v0.47.0 are signed with Rastrillo's release SSH key. The signature in `checksums.txt.sig` covers `checksums.txt`, and the same key signs the release's Git tag. The public key is in `hack/allowed_signers`. [Getting started](/docs/getting-started) explains how to verify a download.

### Changed: go fix and golangci-lint in a new app's gate

- `rastrillo new` adds two lanes to `make ci` and `.amadan/ci.d/`. `fix-check` fails when `go fix` would change the code; `go fix -tags browser,perf ./...` applies the changes. `lint` runs golangci-lint v2.15.0 with errcheck, errorlint, forcetypeassert and wastedassign, set in the new `.golangci.yml`. errcheck ignores `Close` and `WriteTo`. To add these lanes to an existing app, copy the two targets, their steps and `.golangci.yml` from a fresh scaffold.
- `make release` in a new app prints a `carlos deploy` command with the
  version it stamped, in place of `carlos ship`, which uploads without
  putting the build live.
- The scaffold passes both lanes. Its perf test checks the error from `closeAll`, the sign-in tests' `TestMain` checks the one from `os.Setenv`, and the migration check builds its message with a `strings.Builder`.

### Docs

- The chat tour follows today's scaffold: `rastrillo new --scaffold
  accounts`, the current `make ci` lanes, and `carlos deploy` with
  `carlos email enable`. Its test now checks each lesson's paths,
  `rastrillo` commands, flags and code names against the app, and runs
  the finished app's whole `make ci`.
- The `crypto` docs now say that sealed blob bytes are not unique, so they must not stand for the plaintext as a key or a replay check. Signing a blob is still fine. The format is unchanged.

## v0.47.0

**Upgrade order: sites first, then the root sends grants.** A receiver older than v0.47.0 refuses a roster snapshot that holds `grants`, and the root does not retry a refused snapshot. Release v0.47.0, deploy every hosted site on it, and only then let the root put grant IDs in snapshots. A snapshot with no grants is unchanged, so old sites still accept it.

**`roster.Member` is no longer comparable with `==`.** It gained a `Grants` slice. Code that compares members with `==`, or uses one as a map key, no longer compiles. Compare the fields you need.

### Added: grant tokens

- `granttoken` lets an agent act for one person on one hosted site. The root signs a bearer token that names the person, the agent, the site and read or write access. Build a verifier with `granttoken.NewVerifier`, make a door with `NewDoor`, and set `door.Or(tokens)` as `api.Config.Verify` and its `Redact` as `api.Config.Redact`. See [granttoken](/docs/reference/granttoken).
- `roster.Member` gains `Grants`, the IDs of the grants a person holds, and `Receiver.GrantActive` says whether one is still listed. Ending a grant at the root cuts the agent off when the site applies the next snapshot. `Store.Put` is not called when only a member's grants change.
- `Actor.String` shows a grant token's actor as `agent:<agent> for user:<sub> grant:<gid>`.
- `handofftest.Root.GrantToken` signs a grant token for tests.

## v0.46.0

With the new `oauth` package, a person can connect Claude Code, Codex,
claude.ai or ChatGPT to an app with only its MCP address. It is an
addition: an app that doesn't mount it sees no change.

### Added: OAuth for agents

- `oauth` makes the app its own OAuth authorization server, as the MCP authorization specification (2026-07-28) describes. A client finds it from a 401. The person signs in and approves on the app's own page, and the client keeps and renews its own token. Merge `oauth.Schema` into `BootSchema`, build the server with `oauth.New`, then register its `Routes` or call `Mount`. List a person's connections with `Server.Connections`, and end one with `Server.End`. See [oauth](/docs/reference/oauth).
- `apitoken` gains connection tokens, which belong to an OAuth connection. Set `Config.Grant` to the server's `Grant`; without it, every connection token is refused. A connection token's actor carries a `Grant` and the session `oauth:<connection ID>`. `List` leaves connection tokens out, `RevokeConnection` revokes a connection's tokens, and `ConnectionOf` names a token's connection. `apitoken.Schema` gains a migration that adds the `connection` column, and it applies with your boot set.
- `api` gains `Challenge`, on `Config` and `Gate`. When it is set, a 401's `WWW-Authenticate` points the client at the app's OAuth metadata. The zero value keeps the bare `Bearer`. When a verifier sets a session for an actor with a `Grant` and the request sends no `Agent-Session`, the gate now keeps it, so an OAuth client's writes pass `RequireAgentSession`.

## v0.45.0

### Added: a default sign-in for new apps

`rastrillo new --auth=signin` and the accounts scaffold now give apps a familiar sign-in flow. `--auth=magic` remains supported as the old name.

- Users sign in with a link sent to their email. If the address is a Keymail inbox, Keymail's own sign-in starts instead. The sign-in flow never shows the word "Keymail".
- After their first sign-in, users can add a passkey, authenticator app, or passphrase. Each method works on its own. They can choose "Not now" and won't be asked again.
- Next time, the screen leads with the method they used last, with "Other ways to sign in" below it.
- Users can add or remove methods on the Sign-in options page. The email link always stays available.
- Your app can add sign-up steps, such as asking for a name. They run after the email address is verified.

The new `signin` package handles the flow, and the scaffold sets it up in one call. Wrong codes and passphrases are limited to 5 per account and 30 per client IP every 15 minutes. An unknown address gets the same response as a wrong code or passphrase. See `docs/site/signin.md` for details.

Keymail is now enabled by default in new apps. When the app server looks up a Keymail address or exchanges a token, it connects only to public internet addresses, never to localhost or a private network. Set `auth.Config.KeymailServers` to limit it to the servers you list.

The authenticator app's QR code has a screen-reader label in the page's language. `totp.Enrolment.LabelledQR` draws a QR code with a label you provide.

### Added: Fiesta 1.6.0, the stack and the spacing gates

Rastrillo pins Fiesta 1.6.0, so `tokens.css` carries `rst-stack`: a column
that spaces a page's blocks by one table, by what each block is and what it
follows (close under a heading, wider before a section, always clear above a
row of buttons). `rst-section` marks a child that opens a section, and
`rst-actions` is a wrapping row of buttons. Markup that doesn't use them
renders as it did. Fiesta's DESIGN.md, "The stack", has the table.

Two gates come with it, for an app's own checks. `go tool fiesta spacing
internal/app/static` (after `go get -tool amadan.net/rastrillo/fiesta/cmd/fiesta`)
refuses every margin, padding and gap that isn't a `var(--rst-sp-N)` step,
with a `/* spacing-allow: why */` comment for the exceptions.
`amadan.net/rastrillo/fiesta/check/rhythm` is an audit for a browser test:
`chromedp.Evaluate(rhythm.Expression("main", rhythm.Options{}), &found)`
reports off-scale gaps, text touching a control, and a heading further from
its content than from the block before it. An app vendoring `tokens.css`
takes the stack with `rastrillo doctor -fix`.

### Changed: Fiesta 1.6.1

Fiesta 1.6.1 updates its three Keymail sign-in examples so they don't display the name Keymail, matching what Rastrillo now renders.

## v0.44.1

This release is v0.44.0 with the passkey registration fix below, and
nothing else.

### Fixed

- `register()` in `webauthn.mjs` now fetches the PRF output under the
  `rpId` you pass it. Some browsers, such as Safari with iCloud Keychain,
  return no PRF output when the passkey is made, so `register()` asks for
  it with a second prompt. That prompt left out the `rpId`, so the browser
  used the page's host instead. If your app registers passkeys under a
  parent domain, for example `example.com` from pages on
  `acct.example.com`, the second prompt found no passkey and `register()`
  failed. The person was left with a passkey your app never recorded.
  Serve `webauthn.JS()` from this release to get the fix.

## v0.44.0

A root app can call its instances with `rootcall`, and `roster` can keep
members' emails out of its own row with `Config.RecordRolesOnly`. Both are
additions: an app that does not use them sees no change.

### Added: root calls

- `rootcall` lets a root app call one of its instances, for example to push the account's plan or read its daily usage. The root signs each request with `rootcall.Caller.NewRequest`. On the instance, wrap the handler with `rootcall.New(...).Wrap(handler)`. It runs the handler only for a request signed for this instance, with this method, path, query and body. The call lives at most 120 seconds and can run the handler only once. Merge `rootcall.Schema` into `BootSchema`: it holds the IDs of calls already used. See [rootcall](/docs/reference/rootcall).
- A call is signed under its own context, `rastrillo/rootcall/v1`. A handoff assertion or roster snapshot signed by the same root key is not accepted as a call, and a call is not accepted as either.
- Use `handofftest.Root.Call` to sign a call as the fake root in tests.

### Added: a roster row without emails

- Set `roster.Config.RecordRolesOnly` to keep members' emails and names out of the receiver's own row, `roster_state.members`. It then holds only subjects and roles. Set it if your instance's database must not hold an email address. Your `Store` still gets every field. The default is unchanged. See [Keep emails out of the receiver's row](/docs/reference/roster).

## v0.43.2

### Added

- `api.Config.MaxResponse` sets the response size limit, and `Config.Gate`
  passes it to the gate. Zero keeps the 2 MiB default. Previously, only a
  hand-built `Gate` could raise the limit. An app using `api.New` could accept
  a large write, store the record, then refuse to return it on a read with
  `response_too_large`.

## v0.43.1

### Fixed

- MCP now accepts request bodies up to the API's `MaxBody` limit. It
  previously capped them at 4 MiB. An app with `MaxBody` set to 16 MiB could
  accept a 10 MB upload through the API but reject it over MCP. Requests with
  bodies over the limit now receive the API's JSON 413 response with code
  `too_large`.

## v0.43.0

If your app does not call `op.Define`, the additions do not affect it.
The changes in the Changed section still apply.

### Changed

- The API and MCP now refuse a read-only token's write as `forbidden`,
  not `invalid`, even if the request has no `Agent-Session` header. The
  access check now runs before the agent-session check. If a client
  retries with the header after an `invalid` answer, it now gets
  `forbidden`: the token can't write, with or without the header.
- MCP checks the caller before it decodes a call's arguments. An agent
  that sent bad arguments to a tool it may not call used to get a field
  error and now gets the refusal. `Invoke` is not called until the caller
  is allowed.
- Every API answer to a request that matches one of its routes carries
  `Rastrillo-Operation: <id>`, a 401 included. A request that matches no
  route doesn't have it.

### Added

- Named operations. `op.Define` declares an operation from an ID, a
  `Spec` and a function. The page calls `Call`, and the API and MCP serve
  its `Descriptor`, with JSON Schema derived from the Go types. See
  [Named operations and parity](/docs/operations).
- `api.Operations` builds a route for each descriptor, as a POST or, for
  a read with `Spec.InQuery`, a GET. `op.None` is the result of an
  operation that returns nothing.
- `api.Served` and `mcp.Served` return what a handler serves, so a test
  can compare what the API and MCP serve.
- Human-only operations. `Spec.HumanOnly` and `Operation.HumanOnly` mark
  an operation only a person may call. Every token is refused, as the new
  `human_only` code (403), before any other check, and MCP hides the tool.
- `route`, a recorder for page routes over chi or `ServeMux`, with
  `route.Operation` and `route.PageOnly` marks. `action.Routes` takes the
  marks on `Get`, `Post` and `Handle`.
- `paritytest`: `Routes` checks that the page table, the API and MCP
  offer the same operations, and `Run` drives a scenario through the page,
  the API and MCP and compares the answers and the stored state.
- `rastrillo routes --check` fails a route with no mark, once the module
  calls `op.Define`. An app that doesn't is held to nothing new.

## v0.42.0

`rastrillo migration` can now identify the app package when other packages
are also under `internal/`. This release fixes package detection. No upgrade
steps are needed.

### Fixed

- `rastrillo migration` identifies the app package under `internal/` by
  finding the package that declares all three variables: `Schema`,
  `BootSchema` and `Models`. Other packages under `internal/` that do not
  declare all three variables, including end-to-end test packages, no
  longer make the command refuse to run. When it can't choose the app's
  package, it lists the candidates. Every migration command accepts
  `-package <name>` to choose a directory under `internal/`, and flags can
  now go after `[dir]` too. `rastrillo dev`'s drift warning uses the same
  package detection rule (discussion #326).

## v0.41.0

Apps can stop `Serve` and `Run` themselves with `Options.Stop`, and `handoff`
can map the root's subject to the one the app's sessions use with
`Config.SubjectFor`. Both are additions: leave them nil and nothing changes.

### Added: `Options.Stop`

- `Options.Stop` lets an app stop `Serve` and `Run` itself. Closing the channel shuts the server down as SIGTERM does: it waits up to 10 seconds for in-flight requests to finish. `Serve` returns nil when they finish in time, and `context.DeadlineExceeded` when a request outlives the wait. With a nil channel, SIGTERM and SIGINT remain the only signals that request a graceful shutdown. The instance and roster guides now show how to use it to restart on a new custom origin.

### Added: `handoff.Config.SubjectFor`

- `handoff.Config.SubjectFor` maps the root's subject to the one the app's sessions carry, such as a row ID that `sessions.UserID` reads. `Consume` calls it after the checks pass and before it marks the assertion as used. If `SubjectFor` returns an error or an empty subject, `Consume` shows the refusal page without marking the assertion as used or clearing the nonce cookie. The person can retry while the assertion is valid. A used assertion is refused before `SubjectFor` runs, but two first uses can race and both call it, so `SubjectFor` must be idempotent. Nil keeps the root's subject.

## v0.40.0

Instances can serve accounts on their own domains. Signed roster snapshots carry the custom origin, and `provision` can attach, verify and detach domains. Deploy this release to every instance before any root sends a custom origin: older receivers reject snapshots with `Origin`. `provision.Create` now reports when a create may have reached the platform despite an error.

### Added: custom domains for instances

- Deploy this release to every instance before any root sends a custom origin. An older receiver rejects a snapshot with `Origin` during `Verify` and returns 403. If `Origin` is absent, the snapshot has the same bytes as before.
- `roster.Snapshot.Origin` carries the account's custom origin. `Sign` and `Verify` accept only an `https://` origin with a lower-case host and no port, and refuse the issuer's own origin.
- The receiver stores the origin alongside the sequence in a new column, added by `roster` migration 0002. `Receiver.Origin` reads it, and `roster.StoredOrigin` reads it at boot. `Config.OnOrigin` runs after the receiver applies and answers a snapshot that changes the origin. The app can then shut down and restart on the new origin.
- `instance.ServingOrigin` returns the stored origin or a fallback. `instance.RedirectToOrigin` returns an error unless the origin uses `https://` and has a host. It redirects requests for other hosts there with status 307, except requests to `/_carlos/*`, `/api/version` and `/healthz`. Keep the roster verifier's audience on the platform host.
- `provision.Console` gains `AttachDomain`, `Domain` and `DetachDomain`, and uses `DNSRecord`, `Attached`, `Domain` and the `Domain*` states. Repeating an attach verifies a domain.
- `provisiontest` serves the three domain endpoints, with `DomainProof`, `ProveDomain`, `DNSReady` and `CertLive`. Its edge serves a verified domain as the instance it names.
- `handofftest.Root.RosterOrigin` signs a snapshot with an origin.

### Added: `Created.MayHaveLanded`

- `provision.Console.Create` sets `Created.MayHaveLanded` beside an error when it sent a create request but received no answer. A 4xx from the following POST does not prove the create failed: the reconciling GET may have found nothing while the first request was still in progress. Keep the host and call again with `Resume: true`.

## v0.39.0

Records mode can suspend people, `provision` can list an app's instances
with their health, and the `signin` partial can leave out its brand. One
behaviour change: a `SubjectFor` that returns `sessions.ErrNoUser` now
reaches `Refused` in every mode. Before, it was a 500 outside
`BlindLinks`. No other upgrade steps are needed.

### Changed: an unknown subject is refused in every mode

A `SubjectFor` that returns `sessions.ErrNoUser` now reaches `Refused` in
every mode, as `ResolveSubject` already did with `BlindLinks`. Before, it
was a 500 outside `BlindLinks`.

### Added: suspending people in records mode

- `auth` can suspend and resume a person (`SetSuspended`), look one up by email address (`UserByEmail`), create one ahead of sign-in (`EnsureUser`) and page through all of them (`Users`). A suspended person cannot sign in and their cookies stop refreshing.
- `SessionCurrent` checks a session against the user's current epoch and suspension, for callers that need suspension to take effect before the 15-minute cookie expires.
- `Config.Now` sets the clock used by `auth` for links and signed sessions.
- `sessions.Sessions.CookieEpoch` reports the epoch a valid signed cookie carries.

### Added: listing instances with their health

- `provision.Console.List` reads a page of the app's instances with the console's health status for each, without probing the instances. It never retries; a 429 or 5xx is a `RetryError`.
- `provisiontest` gains the list route, `Sleep`, `Fail`, `CatchAll`, `ScriptList` and `MakeReady`.
- `sessions.SigningKey.Keypair` returns the key for signing assertions.

### Added: `HideBrand` on the `signin` partial

Pass `HideBrand: true` to the `signin` partial to leave out its brand
column (mark, name and pitch) when your page draws the app's mark and
name around the card itself, as estilo's Oficina door does. Drop any CSS
rule you used to hide `[rst-signin-brand]`. `Brand.Name` is still
required: the heading and `signin-title` name the app with it. Without
the key the screen is byte for byte what it was.

## v0.38.0

One way in on the sign-in screen, one header row on a phone, and
Fiesta 1.5.0. Three changes need you before you upgrade. First, the
phone shells draw one header row, and `scheme-menu` is three icon
buttons instead of a dropdown that no longer takes `MenuGroup`. Second,
`Taround` is a new locale template function, so an app that defines its
own must rename it. Third, `lastsignin.Record` and `auth.Remembered` gain
a field, so a positional literal such as `Record{method, address}` no
longer compiles: name the fields. A passkey record may now carry an
address, so code that took "passkey" to mean "no address" should read
`Address` instead. Fiesta 1.5.0 also draws one focus ring on every field.
An app with its own catalog for a
language rastrillo does not ship must add the seven new
`rastrillo.ui.signin_*` keys, or `generate --check` fails.

### Changed: one header row on a phone, and an icon scheme control

`scheme-menu` is now three icon buttons, Light (sun), Dark (moon) and
System (monitor), instead of a dropdown of words. A layout from an
earlier release shows the icons where its dropdown was. It no longer
takes `MenuGroup`; callers that pass it have that argument ignored.
`Taround` is a new locale template function. An app that defines its
own `Taround` must rename it.

On a phone, the `topbar`, `console` and `sidebar` layouts now show one
header row: the way back, the app's name and the person's avatar. All
three show the sections as an index page, so no section sits behind a
Menu button. The avatar opens the account card, which holds who is
signed in, Appearance, Language and the account links, in that order. An
app's own `layout.html` does not change. To adopt the new one, follow
"Upgrading to one header row" in the templates guide.

- In `topbar`, the index is a Menu page at `/menu`, marked with
  `view`, and every other page goes up to it. `rastrillo new --shell=topbar` writes `templates/menu.html`, the
  `/menu` route and its action.
- A new `upLabel` block names a page's parent when it is not the
  index. `topbar` gains `profile`, `view` and `up`, so the three
  shells now share one set of blocks.
- `topbar` loads `shell.js` and `shell.css` instead of `transition.js`,
  and `Serve`'s speculation rules prerender its navigation as they do
  for `sidebar` and `console`.
- `locale-menu` takes `Card`: inside the account card it is a Language
  row whose list opens as a sheet on a phone.
- `rastrillo doctor` names a layout that still has the old phone menu
  card or back strip.
- Under `--auth=magic`, Sign in and Sign out are the account card's
  last item. The card's Sign out form opts out of `busy.js` with
  `data-busy="false"`. A page whose only form opts out of `busy.js` no
  longer loads it.
- `ui.Attributes` reads the attributes of every start tag in a
  template, with comments left out.
- Rastrillo pins Fiesta 1.4.0.
- The components gallery and its shell demos use the one header row,
  and the `topbar` demo has a Menu page. `ui.Styleguide`'s shell
  samples are Fiesta 1.4.0's.
- `examples/blog` is a `topbar` app with a Menu page, written without
  scripts. Its `go.mod` has `ignore ./actions`, because `go mod tidy`
  cannot read an action directory named `[id]` as a package.

### Changed: the gallery is Rastrillo components, at `/components/`

The gallery at rastrillo.org/design-system is now called Rastrillo
components and moves to rastrillo.org/components/. Each partial is
shown there beside the Go call that renders it. The look is Fiesta's,
so the parts Fiesta owns are now documented only on Fiesta's design
system: the tokens, the UI primitives (markup you write by hand, such
as buttons, cards, data grids and the modal), and what each stylesheet
and script is for. Each is linked from the gallery, in the theme and language you are
reading.

On "Dates, numbers and names", the `date`, `number` and `money` calls
are now shown beside the examples, and each example is that call's
output for the page's language. No other sample renders differently.

Old addresses keep working. `dsgen -redirect-from /design-system` adds
a `_redirects` file that answers every address the gallery published
there with one 301: to the same page under `/components/`, or to
Fiesta's page for the tokens and UI primitives. dsgen's default
`-mount` is now `/components`, so if you run dsgen without `-mount`,
your tree moves there too. Passing `-mount /design-system` keeps that
address, but the tokens and UI primitives pages are gone either way:
without `-redirect-from`, their old addresses answer 404.

rastrillo.org switches at its next sync. Its build runs dsgen with
`-mount /components -redirect-from /design-system` and publishes
`_redirects` at the site root. The homepage's links and labels change
to the new name and address. Until that sync, the site still serves the
gallery at `/design-system/`.

### Added: one way in per screen, behind `auth.Config.SigninOneWay`

The shipped sign-in screen can now offer one way in per page: the way
this browser used last, with **Other ways to sign in** below it. That
opens a chooser page (`?ways=1`), whose rows each open one way's own
page (`?way=email`, `?way=passkey`, or `?way=` a federated provider).
The option is off by default, and off, the screen is byte for byte what
it was. It needs `SigninScreen`.

On that screen:

- `SigninState.Federated` (an `auth.FederatedDoor`) is a sign-in another
  service runs, such as Oficina ID. The page sets it, as it sets
  `Passkey`.
- `SigninState.AppProblem` shows a problem only your app can name, such
  as a refusal, and can draw the email field instead of a one-tap. It
  works with the option off too.
- A problem, `force=1` or a refusal draws the email field. Sent,
  Continue and Confirm are unchanged, and Sent keeps **Use a different
  email**.
- A step-up offers only ways that sign in here, never the federated one.
- Every chooser link, **Back** and **Use a different email** keep
  `return_to`.
- The passkey button is drawn disabled until its script enables it, so
  the page does not move. Where a passkey can't work, the script opens
  the email way.
- With a passkey door, the email field offers saved passkeys in its
  autofill.

Seven new strings, `rastrillo.ui.signin_ways`, `signin_ways_title`,
`signin_way_email`, `signin_back`, `signin_federated`,
`signin_passkey_noscript` and `signin_passkey_unavailable`, are in all
twelve catalogs. An app with its own catalog for a language rastrillo
does not ship must add them, or `generate --check` fails.

The one-way door is styled by Fiesta 1.5.0, which Rastrillo now pins:
every button on it is a pill, its small controls are quiet text
buttons with a chevron, the chooser is a box of compact rows, and every
field has one focus ring instead of two. The door carries
`rst-signin-door="one-way"` and its rows sit in `rst-signin-ways`.

### Added: `lastsignin` remembers a federated sign-in

`lastsignin.MethodFederated` records a sign-in another service vouched
for, with a `Provider` from a closed set (`lastsignin.ProviderOficina`).
A passkey or federated record may carry the address of the person who
just signed in, when the caller has resolved it. `Remember` still writes
only what it is given. `Config.AttemptCookie` is now optional. An older
build reads the new records as invalid and clears them.

### Added: conditional mediation in `webauthn.mjs`

`authenticate()` takes `mediation` and `signal`. With `mediation:
"conditional"` it offers passkeys in the autofill of a field marked
`autocomplete="username webauthn"`. It refuses to run where the browser
lacks conditional mediation (`conditionalAvailable()`) or when a
`legacyRpId` is set. A call without either is the same request as
before.

### Added: instances under a root app

- `instance` reads from the environment whether an app runs under a root app or standalone, and refuses to start if neither or both are set.
- `handoff` signs members in from the root: `Enter`, `Consume`, `Renew` and `Sweep`, with a refusal page the app can brand.
- `roster` receives signed snapshots of the full roster from the root. A database lease coordinates applies across processes, and `Suspended` reports the instance's state.
- `handoff/handofftest` is a fake root for tests.

### Added: `rastrillo new --scaffold` picks the app's shape

`single`, the default, is the app `rastrillo new` used to write, with
two changes:

- Its tests sit beside the code in `internal/<app>/`, as package
  `<app>_test`, instead of in `internal/<app>test/`.
- The migration check is a test, `TestModelsMatchMigrations`, so
  `go test ./...` runs it. `make ci` has no `migration-check` step, and
  `modeldiff` and `TestModelsMatchMigrations` are refused as app names.

`accounts` is `single` with sign-in by emailed link, the app
`--auth=magic` writes. `bare` is a page and a route on Go's
`http.ServeMux`, with no database, no sign-in and no `Makefile`: its
gate is `go test ./...`, and `--design-system=false` leaves out its
templates and static files. `home` and `hub` are not built yet. Apps you
already have change nothing.

Two commands now work on a `bare` app:

- `rastrillo dev` skips `generate` in an app with no `manifest/`,
  `actions/` or `gen/`, and only rebuilds.
- `rastrillo doctor` on an app with no design system says there is
  nothing to compare and runs its other checks.

### Added: `perftest.Screens` takes a list of routes

Set `ScreenConfig.Patterns` to your `http.ServeMux` routes instead of
`Routes`, which needs a chi router. A trailing `{$}` is dropped, so
`"/{$}"` is the screen `GET /`. A subtree pattern such as `"/admin/"` is
a mount and fails, like chi's `/*`, until an `Opaque` group lists its
screens or a record skips it. Apps that set `Routes` change nothing.

### Fixed

- `rastrillo migration` finds an app whose name ends in `test`. It used
  to skip that package as if it were the old test directory.

## v0.37.0

Numbers and dates in the reader's language. Two changes alter what an
existing app does without a compile error, so read them before you
upgrade. First, `{{number}}` and `displayValue` now draw from the CLDR 48
packs, and some figures change: Spanish and European Portuguese no
longer group four digits, French groups with U+202F, Swedish writes
U+2212, and NaN and the infinities are localised. Second, `date` is a
new locale template function, so an app that defines its own `date`
must rename it. An app with its own catalog for a language rastrillo
does not ship must also add the five `rastrillo.ui.number_*` keys, or
`generate --check` fails.

### Changed: `{{number}}` writes CLDR 48, from the packs

`{{number}}` and `displayValue` now format from the same CLDR packs as
`money`, instead of `golang.org/x/text`, whose data was older. Some
figures change, toward what CLDR 48 and browsers write: `es` and
`pt-PT` leave four digits ungrouped (`1234`, was `1.234`); French
groups with U+202F (was U+00A0); Swedish writes U+2212 for minus. A
locale whose pack is not linked formats in the app's default locale, as
money does, not in English, and logs once which pack to import. NaN and
the infinities are written in the locale's symbols and pattern, as ICU
writes them (`−∞` in Swedish, `epäluku` in Finnish; English is
unchanged). Check any test that pins a formatted number.

### Added: dates in the reader's language

`{{date $L .At "dayYear"}}` writes a `time.Time` in the locale's CLDR
48 pattern: "Friday, 20 November 2026", "Freitag, 20. November 2026",
"9:09 PM". The kinds are `day`, `dayYear`, `short`, `date`, `dateYear`,
`monthYear`, `month`, `year`, `time` and `stamp`. The new `dates`
package gives the same in Go (`dates.For(locale).Format`), with the
first day of the week, a calendar's column heads, and how a date typed
in numbers is ordered and separated. `dates.Assets()` serves
`dates.mjs`, which draws the same patterns in the browser, byte for
byte. The patterns are in the language packs, so linking a language
links its dates; 418 of the 429 shipped locales have them, and
`hack/cldrdates/coverage.tsv` says why the other eleven do not (another
calendar, chiefly). Those write ISO dates; among them is `zh-Hant`, so
`zh-TW` readers too. Moved from Mapa, whose semantics are kept. Each
pack's binary grows by its dates (en, the largest, by about 75 KB of
source). `date` is a new locale function, so an app that defines its
own `date` template function must rename it. Years 1 to 9999 are
drawn (`dates.FirstYear`, `dates.LastYear`); outside them, and for a
locale with no dates, Go and `dates.mjs` both write ISO 8601, and
`dates.mjs`'s `order()` falls back to `ymd` as Go does (Mapa's copy
said `dmy`).

### Added: exact decimals, places and percent in `{{number}}`

`{{number $L v}}` takes a `number.Decimal` ("1200.5") and writes it
exactly, never rounding. Words after the value set the format:
`"plain"` (no group marks), `"places" 2`, `"percent"`. A plain string
is still formatted only when it is an integer. In Go, the new `number`
package has `Format`, `FormatFloat` and `InputValue`. `make money-cldr` now holds
`number.Format` to ICU in every shipped locale.

### Added: a number field that reads as money does

`form.Number` reads a plain number in the page's locale, exactly, by
money's rules: one plausible reading is taken, the page's own group
mark wins (`1,500` is 1500 in English, `1.500` in German), and text
with two readings (`1.500` in English) is refused with both named.
Read it with `parsed.Number`, a `number.Decimal`; seed it with
`form.SeedNumber`; draw it with the new `field-number` partial.
`LocaleEcho`, `Strict` and `Negative` work as for money, and
`StoredNumber`, the value the form was drawn with, keeps an unchanged
seed. The readings are
`number.ParseNormalized` and `number.Parse`. Five new keys,
`rastrillo.ui.number_*`, are translated in the twelve shipped
catalogs: an app with its own catalog for another language must add
them, or `generate --check` fails. Money's reading moved into a shared
internal package so the two cannot drift; money reads exactly as
before.

### Added: the browser's locale from the header alone

`Locales.NegotiateHeader(header)` is the declared locale an
`Accept-Language` header asks for, or the default. It ignores the
`/xx/` prefix and the `rastrillo_locale` cookie that `Middleware` and
`Negotiate` honour first, for an app with one language that formats
for each reader's browser. Apps no longer build a bare request to get
this.

## v0.36.0

### Changed: a GET is no longer held for its spinner

`busy.js` used to hold every submit for at least 650ms so its spinner
could be seen, so a search answered in 10ms took about 700ms. A GET now
goes at once, and its form still refuses a second submit. Its button
shows the spinner only if the page is still there 500ms later; a faster
answer shows nothing. A POST is unchanged. The submitter's `formmethod`
beats the form's `method`, and a form with no method is a GET. The rule
comes from Fiesta 1.3.0. `busy.js` is app-owned: `rastrillo doctor
--fix` takes the new copy.

### Added: an option to sync each commit to storage

Pass `db.DurableCommits()` to `db.Open`, or set
`Options.DurableCommits` when `Serve` opens the database, to use
`synchronous(FULL)`. SQLite waits for a disk sync after each commit,
helping preserve recent commits through a power loss or operating system
crash. With the default `NORMAL` setting, an app crash does not lose
committed data, but a power loss or operating system crash can lose
recent commits without corrupting the database.

In the v0.34.0 benchmark, the toggle rate fell from about 5,700 per
second with `NORMAL` to about 182 with `FULL`. The default remains
`NORMAL`. `rastrillo.OpenDB` and `dbtest` always use `NORMAL`.
Requested in
[discussion #261](https://amadan.net/rastrillo/rastrillo/-/discussion/261).

### Added: mail through the CARLOS platform, with no credential

`mail.FromCarlos(prefix, logger)` sends through the platform's mail verb
when the CARLOS agent sets `CARLOS_MAIL=submit`. The From address is
`<prefix>_MAIL_FROM`. Without `CARLOS_MAIL`, it uses `<prefix>_SMTP_*`,
as `FromEnv` does. With neither, it returns an error: call it where the
app refuses to start without mail. `FromEnv` is unchanged.

A refusal is a `*mail.SubmitError` with `RetryAfter`. A 429 is never
retried; a 503 is retried 3 times within the caller's deadline. A 200
without a message id is `mail.ErrUnconfirmed`, and is not retried.
Under submit, non-ASCII headers are RFC 2047 encoded, long headers are
folded, and the body is quoted-printable.

### Added: blind email-link storage

Set `auth.Config.BlindLinks` to use your own link store and resolve its
opaque lookup key to a session subject after redemption. The store holds
only token hashes, lookup keys, purposes and expiry times. This addresses
issue #2 for apps that must never store an email address, including an
encrypted one. Apply `sessions.Schema` and your link schema; `auth.Schema`
is not needed.

Use a mailer that delivers without keeping or logging recipients.
`BlindLinks` disables Keymail and cookies that remember addresses. It
omits log attributes and underlying error text. Match configuration and
operation failures with `errors.Is` and `auth.ErrBlindConfiguration` or
`auth.ErrBlindOperation`.

Existing SQL and records sign-in behavior stays the same. Before switching
an app, stop old writers, invalidate pending links, and migrate or revoke
address-based sessions and their related records. This option does not
scrub old database files, WAL files or backups. `secure_delete` cannot
erase earlier WAL frames. Legacy `Config.Blind` still stores decryptable
link addresses. One records-mode log label changes from “user for address”
to “subject for address”.

See the [blind auth store spec](docs/superpowers/specs/2026-11-13-blind-auth-store.md)
for the store contract and Contra/Home setup.

### Fixed: importing `password` no longer leaves about 19 MB of idle heap

`password` used to compute its decoy hash, which sign-in checks for an
unknown email, when a program started. Every program that imported
`password` ran a full Argon2id hash, even if it never served sign-in,
and kept about 19 MB of heap while idle. The decoy is now a precomputed
constant. Unknown emails still take as long to check as known ones. A
test fails if the Argon2id parameters change without updating the
decoy.

## v0.35.0

### Security: Go 1.26.11

Go 1.26.11 fixes GO-2026-6859 in `net/http`. Rastrillo's gate now runs
on it, and `rastrillo new` writes it into a new app's Makefile. Under Go
1.26.10, `govulncheck` reports GO-2026-6859 and `make ci` fails.

In an app made before this release, replace the Makefile's
`export GOTOOLCHAIN = go1.26.10` with `export GOTOOLCHAIN = go1.26.11`,
then run `make ci`.

### Added: `rastrillo csp` finds markup the default CSP blocks

Rastrillo's default Content-Security-Policy blocks `style` attributes,
`<style>` blocks, inline scripts, `on*` handler attributes and
`javascript:` URLs. The browser drops them without an error on the
page, so the page just looks or behaves wrong. `rastrillo csp` reads an
app's templates, the string literals in its Go files and its scripts,
and names each of these with what to write instead.

A new app runs it as `make csp`, which `make ci` includes. To add it to
an app made before this release:

1. Add a `csp` target to the Makefile that runs `rastrillo csp`, and add
   `csp` to the `ci` target's list.
2. Add an executable `.amadan/ci.d/18-csp` containing:

   ```sh
   #!/bin/sh
   exec make csp
   ```

### Fixed: framework markup the default CSP blocked

`rastrillo csp` found two places where the framework itself used markup
the default CSP blocks.

- The confirm page `auth` shows when a person opens the link from a
  sign-in email styled itself with a `<style>` block that the default
  CSP blocked, so it showed unstyled. The default `style-src` now allows that block by its
  hash.
- The gallery's list-grid and people samples set `--rst-cols` in a
  `style` attribute. Both now use a class. If your app copied either
  sample, `rastrillo csp` finds the copy.

### Changed: the size gate says how to split

When a directory goes over 5,000 lines, `rastrillo budget size` now says
where each feature goes and where shared code goes, and to record an
exemption only if the split must wait. The old message offered the split
and the exemption as equal choices, and agents took the exemption.

"Splitting by feature" in `docs/site/testing.md` now matches the
scaffold: a feature package has a `Deps` struct and
`Mount(routes *action.Routes, deps *Deps)`, and shared models move to
`internal/<app>/core`. The old page put them in the app package, which
the features can't import without an import cycle. The scaffold's
`AGENTS.md` and `skill/screens.md` say the same.

## v0.34.0

### Changed: most commits skip a disk sync

`rastrillo.OpenDB`, `db.Open` and `dbtest` now open SQLite with
`synchronous(NORMAL)`. SQLite's default, `FULL`, syncs the write-ahead
log to disk on every commit. `NORMAL` skips that sync on most commits.
In a one-core TodoMVC benchmark, toggles rose from about 182 to an
average of about 5,700 per second.

This changes what survives a power cut. A power cut or an operating
system crash can now undo recent commits. `NORMAL` does not corrupt the
database, and an app crash does not lose committed transactions. No
setting brings back `FULL` yet. If your app needs every commit on disk
before it returns, stay on v0.33.0 and say so on
[#261](https://amadan.net/rastrillo/rastrillo/-/discussion/261).

### Changed: the look comes from Fiesta 1.2.0

Rastrillo's stylesheets, themes and most of its scripts now come from
[Fiesta](https://fiesta.rastrillo.org) 1.2.0, the design system that
began as Rastrillo's `ui/`. Rastrillo no longer keeps its own
`tokens.css`, `shell.css`, themes or the scripts Fiesta ships:
`rastrillo new`, `doctor` and the gallery use Fiesta's files. A change
to the look is now a Fiesta release and a new pin in `go.mod`. Pages
look the same, apart from the column shell's menus, below.

Rastrillo keeps two scripts of its own. `live.js` is unchanged.
`rastrillo.js` is now the fragment shim behind `data-poll`, and it
writes the `rastrillo_scheme` cookie when someone picks a colour scheme.
Closing menus on Escape or a click elsewhere, dragging a switch, the
pressed state on iOS and applying a scheme without a reload move to
Fiesta's `fiesta.js`. If you delete `rastrillo.js`, menus and the
scheme menu still work, but the scheme choice is lost on the next
reload.

Fiesta's scripts bring these fixes:

- A select that is disabled, or sits in a disabled fieldset, now
  disables its searchable box too.
- Resetting a form redraws its selects' boxes.
- A read-only date field refuses edits.
- Resetting a form no longer races a date field saving its value as it
  loses focus.
- The select and date scripts read each string from its attribute,
  then from Fiesta's table for the page's language if the page loads
  one, then, for the labels they show, from English.

Two files join the ones `rastrillo new` copies into `static/`:

- `fiesta.js` loads first on every page, through `pageScripts`. An app
  without `PagesConfig.Assets`, or a page rendered outside `ui.Pages`,
  asks for `static/fiesta.js` whether the app has it or not. If it
  doesn't, that request is a 404, which breaks nothing.
- `copy.js` runs the Copy button on `rst-snippet` and loads on a page
  that shows one. It also loads on every live or polling page and every
  page rendered outside `ui.Pages`, because those pages load every
  script. No partial writes a snippet yet.

The calendar is now `window.fiestaCalendar`; it was
`window.rastrilloCalendar`. If your own script calls it, rename the
call.

Each page's CSS is smaller. On a page that runs no script of its own,
the page's slice of `tokens.css` now drops the rules for a hook's
variants the page never writes, and the class forms, such as `.rst-btn`
beside `[rst-btn]`, that it can never match. A page with a script that
isn't the framework's, an inline script, an `on*` handler or a
`javascript:` URL keeps them all, and so does a live page. Treat a
framework script you edit as your own: a page that loads it keeps
every rule. Markup built
in Go, a function or data value returning `template.HTML`, already asks
for the hooks it shows with `needs`. It now asks for the hooks it writes
as classes too: `{{needs "rst-btn"}}` keeps the rules for both
spellings. `make perf` names any hook a page is missing.

A live page may now weigh 34.7 kB before its component scripts, up
from 33 kB: its limit counts every framework file, including
`fiesta.js`.

The column shell's language and scheme menus move from the top of
`<main rst-page>` to a footer row after the content, because a dropdown
belongs in a row beside what it acts on, not on a line of its own. The
other shells don't change. A new app gets the new column layout. Your
app's own copy keeps its menus where they are. To move them, make this
edit to `templates/layout.html`, after `doctor --fix` (the footer row's
style is in the new `tokens.css`):

```diff
 <main rst-page id="main">
-{{block "locale" .}}{{$L := localizer $}}{{template "locale-menu" dict "L" $L "Items" (opt $ "Locales") "Return" (opt $ "Return") "Action" (path $ "/_locale")}}{{end}}{{block "scheme" .}}{{$L := localizer $}}{{template "scheme-menu" dict "L" $L "Scheme" (opt $ "Scheme") "Return" (opt $ "Return") "Action" (path $ "/_theme")}}{{end}}
 {{template "region:notice" .}}
 {{template "content" .}}
+<footer rst-page-foot>
+{{block "locale" .}}{{$L := localizer $}}{{template "locale-menu" dict "L" $L "Items" (opt $ "Locales") "Return" (opt $ "Return") "Action" (path $ "/_locale")}}{{end}}{{block "scheme" .}}{{$L := localizer $}}{{template "scheme-menu" dict "L" $L "Scheme" (opt $ "Scheme") "Return" (opt $ "Return") "Action" (path $ "/_theme")}}{{end}}
+</footer>
 </main>
```

If your line differs, move the one you have.

To upgrade:

1. After upgrading, run `go mod tidy`. Fiesta's module brings small
   bumps to `golang.org/x/text`, `x/mod`, `x/tools`, `x/sync` and
   `x/crypto`.
2. Run `rastrillo doctor --fix` to take the new files. Until you do,
   the app's vendored-files test fails.

   `doctor` refreshes two pairs together: `rastrillo.js` with
   `fiesta.js`, and `datetime.js` with `calendar.js`. Running the old
   `rastrillo.js` beside `fiesta.js` isn't supported, and the old
   `datetime.js` looks for `rastrilloCalendar`. If you own one file of
   a pair, `--fix` leaves both and says why. Add the other to
   `vendoredIsMine` too, or pass `--force` to refresh both.
3. If a layout links each script by hand and has no
   `{{range pageScripts}}`, add this line right after its
   `rastrillo.js` tag:

   ```html
   <script defer src="{{path $ (asset "static/fiesta.js")}}"></script>
   ```

   `doctor` names each layout that needs it. Without it, menus stop
   closing on Escape and switches can't be dragged. A layout with
   `{{range pageScripts}}` already loads `fiesta.js`. You can instead
   replace the layout's script tags with `{{range pageScripts}}`, as
   v0.31.0's "each page sends only the CSS it can show" explains.
4. Optionally, move the column menus as above.

Also changed:

- The gallery at rastrillo.org/design-system offers `fiesta.js` and
  `copy.js` for download.
- Rastrillo's own size checks on `select.js` and `datetime.js` are
  gone. Fiesta owns and checks those files.

### Added: a read pool for sessions, off by default

`db.DB.Reader()` returns the read pool, and `sessions.Config` and
`auth.Config` accept an optional `Reader`. When set, session lookups and
`sessions.List` use the read pool. Nothing sets it for you. On one core
under heavy mixed load, writes were 2–6x slower. On four cores it helped
both reads and writes. Leave it nil unless a mixed-load test on your
instance shows it helps. Signed-mode `sessions` and records-mode `auth`
refuse a `Reader`.

## v0.33.0

### Changed: live pages let a hibernating instance sleep

`live.js` now opens its stream with `carlos_hold=1`. On a CARLOS route
that hibernates, the edge holds a marked stream while the instance
sleeps (carlos/platform#432, platform v0.33.7), so an open live page no
longer keeps the instance awake, and live pages can go on any route.
The edge strips the marker; off CARLOS the stream handler ignores it.
When the instance wakes, each open page fetches its regions once.

`live.js` also waits longer between reconnects when a stream ends as
soon as it opens, which is how the edge answers once its stream limit
is reached. Before, it reconnected every second.

After upgrading, run `rastrillo doctor --fix` to re-copy `live.js`.
Until you do, the app's vendored-files test fails, and a hibernating
instance with an open live page stays awake. If you set
`live.Config.Lifetime`, keep it at 30 seconds or more.

### Changed: an app with no `-addr` listens on `$PORT`

`rastrillo.Serve` now reads the `PORT` variable that Render, Railway,
Heroku-like hosts and Cloud Run set. It listens on the first of: a
socket systemd hands over (`LISTEN_FDS`), `-socket`, `-addr` or
`Options.Addr`, `:$PORT`, then `:8080` as before. On CARLOS nothing
changes: the platform hands the app its listener, which comes first.

Two cases behave differently. An app started without `-addr` from a
shell or host that sets `PORT` now listens there instead of on 8080.
And a `PORT` that is not a number from 1 to 65535 stops the app with an
error naming the value, where it used to be ignored. Pass `-addr` to
keep the old address either way.

### Added: hosting elsewhere

[Hosting elsewhere](docs/site/hosting-elsewhere.md) covers running an
app off CARLOS: what the platform did that you then provide, a systemd
unit with Caddy and Litestream, a container image, container platforms
and Kubernetes.

## v0.32.0

### Changed: a base path refuses the instance's own host as its origin

`basepath.FromEnv` now returns an error when the origin is
`CARLOS_HOST`, the instance's own hostname, because that hostname never
points at the hub. A path-routed tenant whose `<APP>_ORIGIN` names its
own host now stops at start and says to set the hub's origin instead:
the `https://` host the hub is served at.

### Changed: a new app finds its address on CARLOS

A new app's `main.go` gets its origin from the new `rastrillo.Origin`,
which reads `<APP>_ORIGIN` when it is set. When that is unset on CARLOS,
the origin is now `https://$CARLOS_HOST`, the instance's own hostname,
and the app logs that it used it. It used to be `http://localhost:8080`,
so the CSRF check refused every form post and sign-in emails linked to
localhost until someone set the variable. Off CARLOS nothing changes:
the origin is `http://localhost:8080`, with the warning.

Behind a custom domain, set `<APP>_ORIGIN` to it: `CARLOS_HOST` is still
the platform hostname there. Under a hub's `/<slug>`, set it to the
hub's origin. A unit tenant (`carlos-app@`) gets no `CARLOS_HOST` from
the platform and keeps the localhost default.

`rastrillo doctor` never edits the `main.go` that `rastrillo new` wrote,
so an existing app changes it by hand. To pick this up in an existing
app, replace `originFrom(logger)` in `cmd/<app>/main.go` with
`rastrillo.Origin("<APP>_ORIGIN", logger)`, using your app's variable,
and delete `originFrom`. An app that already sets `<APP>_ORIGIN`
everywhere it runs needs nothing.

### Changed: the agent skill plans ports, enhances pages and asks first

The skill an agent reads gains three topics. `skill/port.md`: asked to
port an app, the agent takes the operator's reason as given, lists the
gains they may not have counted, maps each feature, then names the
costs, the plan and the questions. `skill/scripts.md`: pages are links
and forms first, enhanced with vanilla scripts as richly as the product
needs, through ES modules, an import map under a CSP hash, and esbuild
when the code outgrows that. `skill/screens.md` opens with what to ask
before the first screen: how polished, the personality (a logo,
colours, typefaces, three words for the feel), a screenshot of a key
flow, and an offer of mockups. `SKILL.md` no longer tells new work to
reach for a manifest first.

## v0.31.1

### Fixed: the chat tour's second step runs as shown

The tour at rastrillo.org/tour showed `rastrillo new chat -auth magic`,
which refuses the flag: Go reads flags only before the app's name. It
now shows `rastrillo new --auth=magic chat`, and its test runs the
command exactly as the page shows it.

## v0.31.0

### Changed: a new app comes ready for live pages

`rastrillo new` now wires [live pages](docs/site/live.md) for you.
`Router` builds the hub, with no topics yet, and the stream is served
at `/live`. `render.go` draws every page through `pages.Render`, so
`live.js` can ask for one region, and the layout carries the live head
tag and the notice. To make part of a page live, declare a topic, mark
a region and call `Notify` after the write: the live guide's "In a new
app" section shows the four edits. A page with no region opens no
stream, so an app on a route that hibernates still sleeps.

A new app's `New` and `Router` now return the hub as well, and
`Configure` takes it and sets `Options.Live`. The notice shows the
flash, which a new app did not show before. Screens generated from a
manifest do not get `Live` or the flash yet: they bring their own page
data. With `-auth magic`, the stream sits behind sign-in.

The five shell layouts call two new `ui` partials: `live-head` in the
head, which writes the live meta tag when the page data carries `Live`,
and `region:notice` just before the content, which shows the page
data's `Notice`. An app's own define of either replaces it. An app owns
the copy `rastrillo new` gave it, so nothing changes in an existing
app. To wire one by hand, follow the rest of the live guide.

### Changed: a live page may weigh 33 kB before its scripts

A live page links the styles for every page's hooks, so it grew with
each screen an app added and failed the first-load check once an app
had a few forms. Its limit is now the most it could ever link, 33 kB
gzipped in every shell, plus `live.js` and the component scripts as
before. A `weight` record in `budgets.txt` for a live page may no
longer be needed: `make perf` says so when it is stale.

### Fixed: no uncaught error when a form's redirect lands on a column, stage or topbar page

A form's redirect to a column, stage or topbar page could log
`AbortError: Transition was skipped` as an uncaught error. These layouts
now load `transition.js` before styles to handle the skipped transition.

After upgrading, run `rastrillo doctor --fix`. It adds `transition.js`
and re-copies `shell.js`. In each column, stage and topbar layout your
app copied, add this before the first stylesheet:

```html
<script src="{{path $ (asset "static/transition.js")}}"></script>
```

Sidebar and console apps may delete `transition.js`. Add
`"transition.js": true` to `vendoredIsMine` in `vendored_test.go` so the
test allows the missing file.

Chromium versions without `document.activeViewTransition` still log the
error. It is harmless and your app remains safe to use.

### Changed: each page sends only the CSS it can show

Each page now links a slice of your `static/tokens.css` with the
rules for the hooks its templates show, plus the rules every page
needs. It also loads `busy.js`, `live.js`, `light.js` and `anchor.js`
only where it uses them. A page looks the same and downloads only the
CSS and scripts its templates call for. Your `tokens.css` stays one
commented file, and an edit to it reaches every slice.

To upgrade:

1. In `render.go`, add `Assets: assets` to the `ui.PagesConfig` that
   `newPages` builds. If your app signs people in, add it to the one
   in `auth.go`'s `newSigninPages` too.
2. In each layout in `templates/`, replace the `static/tokens.css`
   line with:

   ```html
   <link rel="stylesheet" href="{{path $ pageStylesheet}}">
   ```

   Then replace the `<script>` lines for `busy.js`, `live.js`,
   `light.js` and `anchor.js`, and the `neededScripts` line (or the
   `select.js`, `calendar.js` and `datetime.js` lines), with one:

   ```html
   {{range pageScripts}}<script defer src="{{path $ (asset .)}}"></script>{{end}}
   ```

   Keep the `rastrillo.js` and `shell.js` lines. Make both edits
   together: a page that links its slice expects the scripts
   `pageScripts` gives it.
3. Run `rastrillo generate` and commit the result.
4. Run `make perf`. A hook in HTML your Go code builds, or in markup
   your own script adds, may be missing a rule from the page's slice.
   `make perf` fails such a page and names the hook. Ask for it in the
   page's template with `{{needs "rst-card"}}`.

An app that makes neither edit keeps working. Its pages link the whole
`tokens.css`, and `make perf` keeps holding them to 40 kB.

What changed:

- New field `ui.PagesConfig.Assets`. With it, `ui.Pages` reads each
  page's templates when it starts for the hooks they show, adds the
  hooks the page's scripts create, and links the slice for them. Pages
  with the same hooks share a slice. A live or polling page links the
  slice for every page's hooks, because HTML it swaps in later may
  carry any of them. `pageScripts` never lists an optional script the
  app has deleted.
- New template functions `pageStylesheet` and `pageScripts`, which the
  five shells' layouts use. Outside `ui.Pages`, `pageStylesheet` is the
  whole `tokens.css` and `pageScripts` is every script. See
  [Templates](/docs/templates#the-page-s-stylesheet-and-scripts).
- `needs` also takes a hook, such as `{{needs "rst-card"}}`, and the
  scripts `busy.js`, `live.js`, `light.js` and `anchor.js`.
- New `rastrillo.Assets.Stylesheet`, which slices a framework
  stylesheet to a set of hooks and serves the slice fingerprinted and
  immutable, and `Assets.Has`.
- A `tokens.css` the slicer cannot read, such as one that uses CSS
  nesting, is linked whole on every page, and `Assets` logs a warning.
  `theme.css` is never sliced.
- `perftest.FirstLoad` holds a page that links its slice to 16,000
  bytes, plus each component script it loads. A live page has its
  shell's own limit, never under 16,000, with `live.js` on top. A page
  that links the whole `tokens.css` keeps 40,000, and its report names
  the two edits above, or says why the file can't be sliced. A page that
  shows a hook whose rule is in the whole `tokens.css` but missing from
  its slice fails, naming the hook and the `needs` to add. See
  [perftest](/docs/reference/perftest#firstload).
- `.rastrillo/budgets.txt` takes `weight GET /path <bytes> <reason>`
  for a page that can't be lighter.
- New apps pass `Assets` in `render.go` and to the sign-in pages.
- New `tmpl.Template.InspectNamed`, which also says which template each
  node is in.

### Changed: API answers are held and checked again as they go out; test the API through a server

The JSON API now holds each answer until the handler has finished, then
sends it. An answer is at most 2 MiB. A bigger one is refused with 422
`response_too_large`, whose message tells the client to ask for a
smaller result, such as with a smaller `limit`. When `api.Config.Verify`
is also an `api.Rechecker`, as `apitoken`'s store now is, the API checks
the token, gate and route checks again before the headers and before
each 64 KiB of the body. A token revoked while an answer is going out
turns the answer into a 401, or cuts the connection once the headers
have gone. See [JSON API](/docs/api#checking-again-as-the-answer-goes-out).

To upgrade:

1. Move tests that send API requests through `httptest.ResponseRecorder`
   onto `httptest.NewServer`. With `apitoken`'s store, every API answer
   through a recorder is now 503 `unavailable`, because a recorder can't
   take a write deadline. Use a client that doesn't follow redirects,
   not `server.Client()`, so a test still sees a 303 or 307 as the
   answer. Tests of your pages can keep their recorders. See
   [Testing the API](/docs/api#testing-the-api).
2. If one of your API handlers answers more than 2 MiB, make it page
   its results.
3. If one of your API handlers writes an `encoding/json` `json.Number`,
   clients now get a JSON number where they got a string. Make sure
   they expect one. An empty `json.Number`, or one that isn't a number,
   now gets a 500.
4. A test that compares an `op.DecodeInput` error with
   `reflect.DeepEqual` against `op.Invalid{Fields: ...}` must add
   `AsSent: true`.

What changed:

- New in `api`: `Gate`, the request pipeline the tree and MCP share,
  with `Validate`, `Wrap` and `Admit`; `Config.Gate`; `Rechecker`;
  `Disclosed`; `Refusal`; and `IsAgentSessionRefusal`. The tree now
  runs on `Gate`.
- New error code `response_too_large`, 422.
- `apitoken.Store` gains `Recheck`, a lookup that writes nothing, and
  is an `api.Rechecker`.
- Each 64 KiB chunk of a rechecked answer gets its own write deadline
  of at most 5 seconds, so your server's `WriteTimeout` no longer bounds
  the whole answer.
- `api.Write` writes an `encoding/json` `json.Number` as the number it
  holds, not as a string.
- New `api.Encode` returns the bytes `Write` sends. MCP uses it to
  encode each tool result.
- New field `op.Invalid.AsSent`. `op.DecodeInput` sets it, and the API
  and MCP keep field names as the client sent them.
- When the API answers 503 `unavailable` while an answer is going out,
  it logs `api: answer withheld` at Warn, with the cause. Middleware
  outside the API that wraps the response writer needs an
  `Unwrap() http.ResponseWriter` method. Without it, every rechecked
  answer is 503.

### Added: MCP for every app, at `/api/v1/mcp`

New package `mcp` serves an app's operations as MCP tools, behind the
JSON API's token check and policy. Claude Code and Codex connect with a
personal token. See [MCP](/docs/mcp).

To add it to an existing app:

1. Run `rastrillo generate`, and commit `gen/` and `api/v1.json`.
2. Build MCP from your API's config and mount it at `/api/v1/mcp`, as
   [MCP](/docs/mcp#mounting) shows.
3. Add `perf  GET /api/v1/mcp/*  skip  the MCP endpoint` to
   `.rastrillo/budgets.txt`.
4. Run `go mod tidy`.

What changed:

- New package `mcp`: `New`, `Config` and `ToolName`.
- A tool call checks your policy with `Admit` and `op.Check` before
  `Invoke` runs. The endpoint refuses a JSON-RPC `id` it can't keep
  exact: a number that isn't a plain integer, or is outside
  ±(2^53−1). A result that isn't an object, when the tool's `Result` is
  an object schema, is an `internal` tool error.
- `op.Descriptor` gains `Destructive` and `Idempotent`, which MCP sends
  to clients as hints. New `op.CheckFlags` and `op.FenceVerbs`, which
  require writes named for undoing or sending something to be
  `Destructive`, and `op.ResponseGuard`, the app's check of what an
  answer discloses.
- `rastrillo.Actor` gains `Grant`, a connection service's grant, and
  there is a new type `rastrillo.Grant`. With a grant, `Actor.String`
  ends in `grant:<id>`, and `LogAttrs` adds `grant_issuer`,
  `identity_issuer` and `grant_audience`.
- `rastrillo generate` sets `Destructive` and `Idempotent` on every
  generated descriptor, and writes `gen.ExposedOperations()`.
- `api/v1.json` gains `destructive` and `idempotent` for each
  operation. The first regeneration of an older file only adds them,
  with no notes. After that, `generate` notes an operation that turns
  destructive. A flag change is never a breaking change.
- New apps serve MCP: `newDoors` builds the API and MCP from one
  config, `Routes` mounts `/api/v1/mcp`, and the README gives the
  Claude Code command. The scaffold's comments that restated the code
  were cut.
- New dependency: `github.com/modelcontextprotocol/go-sdk` v1.8.0. It
  brings `github.com/google/jsonschema-go`,
  `github.com/segmentio/encoding` and `github.com/segmentio/asm`,
  `github.com/yosida95/uritemplate/v3`, `golang.org/x/oauth2` and
  `golang.org/x/time`.

### Changed: pages download less

`rastrillo.Assets` now serves the framework's files in `static/`
minified and gzipped, so every page is lighter with no change to your
app. Your copies keep their comments. Your own files are served as
written.

To upgrade:

1. No action is needed for the smaller files.
2. To load `select.js`, `calendar.js` and `datetime.js` only on pages
   that use them, replace their three `<script>` lines in
   `templates/layout.html` with one:

   ```html
   {{range neededScripts}}<script defer src="{{path $ (asset .)}}"></script>{{end}}
   ```

   A layout that keeps the three lines still works and loads all
   three on every page. Fields you wrote yourself, or field partials
   you redefined, load their scripts if their markup carries the
   `data-rst-*` attribute; if the attribute comes from your data, add
   `{{needs "select.js"}}` (or `"datetime.js"`) to that template.
3. Run `rastrillo generate` and commit the result. The field partials
   changed, so their compiled code changed too.
4. `make perf` now checks how much framework CSS and JS each page
   loads, and fails on every machine, not only on CI. If it fails, it
   lists files that grew, if any. `rastrillo doctor --fix` puts back a
   file you did not mean to change.

What changed:

- `Assets` serves each vendored file under `static/` minified, with
  gzip for a browser that accepts it. Its URL hash is of the bytes
  sent. A file the minifier cannot read is served as written.
- New template functions `needs` and `neededScripts`. The field
  partials call `needs`, and `ui.Pages` works out each page's scripts
  when it starts, from those calls and from the `data-rst-*`
  attributes in the page's markup. A page with a live region or a
  polling fragment loads all three scripts. See
  [Templates](/docs/templates).
- The four shells' layouts load component scripts with
  `neededScripts`.
- New `perftest.FirstLoad`, which `perftest.Screens` also runs: 40 kB
  of framework CSS and JS, gzipped, for a column or topbar page, plus
  each component script it loads. See
  [perftest](/docs/reference/perftest).
- New `tmpl.Template.Inspect`, which visits each template and its
  nodes.
- New dependency: `github.com/tdewolff/minify/v2` v2.24.19.

## v0.30.2

### Fixed: the console rail's current item draws its ring and shadow whole

The console rail's current item draws its ring and shadow whole. Before, the rail cut them off at its edges. Apps own their tokens.css, so copy it again to get the fix.

## v0.30.1

### Fixed: no uncaught error when the browser skips a page transition

Navigating with motion on could log `AbortError: Transition was skipped` as an uncaught error in the browser console, and browser tests built on the harness failed on it. The browser skips a page transition in some cases and rejects its promises, and the shell never handled them. The shell now handles them and ignores only that skip. Other errors still show. Upgrade and run `go mod tidy`, then follow the asset and layout upgrade steps in the release above that fixes skipped transitions on column, stage and topbar pages.

## v0.30.0

Compiled templates, serving an app under a path on a hub's domain, live pages, routes you can list and check, sign-in with Microsoft Entra ID or Google Workspace, a PDF writer, and builds on Go 1.27. Rastrillo now needs Go 1.26. The first four sections include upgrade steps for existing apps. Read them before you upgrade. If you build browser tests with `-tags browser`, port them for chromedp v0.21.

### Changed: Go 1.27 builds; run `go mod tidy` after upgrading

Apps that use rastrillo failed to build with Go 1.27. Go 1.27 enables the `jsonv2` experiment by default. The pinned `github.com/go-json-experiment/json` version did not compile with it. Rastrillo now pins a version that compiles with Go 1.27 and requires Go 1.26. After upgrading rastrillo, run `go mod tidy`. It updates the `go` line in your `go.mod` to at least `1.26.0`.

The new version handles several JSON tag options differently. Check types used by `op.DecodeInput` or `api.Write`. A named field tagged `,inline` or `,unknown` is now nested under its field name. Embed the field to keep its members flat. A `format:` tag makes input decoding refuse the member and makes `api.Write` panic. Remove the `format:` tag. Implement the formatting in JSON methods on the field's type. `,string` now works only on fields encoded as numbers. Remove it from slices, maps, and structs.

### Changed: compile templates; `rastrillo generate` runs your app to capture them

`rastrillo generate` now compiles your templates to Go. A compiled page
renders the same bytes as `html/template`, faster. It writes
`rastrillo_templates_gen.go` into each package that builds a template
set; commit those files. A template it cannot compile renders through
`html/template` as before, and `generate` prints a line naming it. A
template you changed since the last `generate` renders through
`html/template` too, and the app logs a warning, so a page never shows
old HTML. See [tmpl](/docs/reference/tmpl).

`generate` now starts your app to find its templates. It builds each
program under `cmd/` whose `func main` calls `rastrillo.Run` or
`rastrillo.Serve` and runs it in a scratch directory, where
`rastrillo.Serve` builds the app and exits before it listens. Anything
its `main` does before that call runs too, such as writing a file or
calling another service. It never starts any other program, so a
migration or a mail-out under `cmd/` does not run; `generate` names it
on one line, and its templates render through `html/template`. The
program it starts gets only `PATH`, `HOME`, `TMPDIR` and `LANG` from
your environment. A database it opens through `rastrillo.OpenDB` or
`db.Open` is a new file in the scratch directory, whatever path is
configured, so capture never opens a real one.

To upgrade:

1. An app on `ui.Pages` changes nothing. An app that parses its own
   templates imports `tmpl` under the old name:
   `template "amadan.net/rastrillo/rastrillo/tmpl"`. `tmpl` has the
   part of `html/template` that Rastrillo apps use. It has no
   `AddParseTree`, no `Tree` field and no package helpers such as
   `HTMLEscapeString`, so keep `html/template` for code that needs them.
2. Run `rastrillo generate` once after upgrading and commit the new
   files. Until you do, `generate --check` fails and names each one.
3. Set `RASTRILLO_TEMPLATE_SHADOW=1` in your tests. Each compiled page
   then renders through `html/template` too, and fails on any
   difference.

What changed:

- New package `tmpl`: a template set with the part of
  `*html/template.Template`'s API that Rastrillo apps use, plus `IsCompiled`, `ShadowEnv` and `DevEnv`,
  and the capture types `rastrillo generate` reads.
- `ui.Pages` builds its pages with `tmpl`.
- `live.Render`, `Has`, `ExecuteRegions` and `WriteRegions` take
  `live.Templates`, which a `*template.Template` and a `*tmpl.Template`
  both satisfy.
- `rastrillo generate` compiles templates for every app, manifests or
  not. `--templates=false` skips that step. `--check` fails when a
  compiled file is missing or out of date with its templates.
- `rastrillo new` runs `go mod tidy` and compiles the new app's
  templates, so a new app passes `generate --check` from the start.
- `rastrillo dev` leaves compiled templates out: it skips the step and
  builds with `-tags rastrillo_dev`, so pages render from the files on
  disk and a stale compiled file cannot break the build. It sets
  `RASTRILLO_DEV=1` for your app.

### Changed: serve an app under a path on a hub's domain; update `flash.Set` calls and add `path` to custom FuncMaps

Set `Options.BasePath` and the whole app answers under `/<slug>` on another app's origin, such as `https://example.com/acme`. Redirects get the base added for you. Links in a page go through the new `path` template function, or `basepath.Path` in Go. The instance's own hostname sends visitors to the product path, or shows a read-only view with `basepath.ServeDirect`. Sign-in does not run under a base path: the hub signs people in. An app that does not set `BasePath` works as before. See [basepath](/docs/reference/basepath).

To upgrade:

1. Change every `flash.Set(w, kind, message)` to `flash.Set(w, r, kind, message)`.
2. The screens `rastrillo generate` writes, and a new app's token page, call a new template function, `path`. `ui.Funcs` includes it. If you build your own FuncMap without `ui.Funcs`, add it, or the templates fail to parse.
3. To serve an existing app under a base path, copy the `basepath.FromEnv` lines from a new app's `cmd/<app>/main.go` into yours, add `Base` to the page data in `render.go`'s `render` and to your error page's data, run `rastrillo generate`, and write each root-absolute URL in your own templates and layouts through `path`. On the token page, pass `Path` through `path`, as in `"Path" (path $ "/tokens")`, and any `RevokePath`, `RevokeAgentPath` or `RevokeAllPath` you set. Check the pages with `basepathtest.Leaks`. Copied layouts keep working at the root without this.

What changed:

- New package `basepath`: `Config` with `Handler`, `Enabled` and `Validate`; `FromEnv` and `SlugFromHost`; `Join`, `Path`, `Base` and `Original`; `OnDirectHost`, `PathRouted`, `PlatformCall` and `ProductURL`; and `RedirectDirect` and `ServeDirect`.
- New package `basepath/basepathtest`: `Leaks` finds links in a page that would break under a base path.
- New option `Options.BasePath`. `Handler` refuses to start with a value `basepath` cannot serve. The framework's own routes, `/healthz` and `/api/version` among them, answer under the base.
- New template function `path`, in `ui.Funcs` and `ui.Pages`, and new field `ui.Localized.Base`, which `ui.ForRequest` fills.
- New method `pow.Form.At` gives a form whose script and worker URLs carry the request's base.
- New error `sessions.ErrPathRouted`. Under a base path, and on the direct host, the row-backed store signs nobody in and never clears the cookie.
- `flash.Set` takes the request. Under a base path the cookie is `rastrillo_flash_<slug>` at `Path=/<slug>`; at the root it is still `rastrillo_flash` at `Path=/`.
- The shells, generated screens, job pages, pow forms and the language and scheme switchers link through `path`.
- `auth`, `password`, `passkey`, `secondfactor`, `totp` and `vault` answer 404 under a base path and on the direct host, and log an error. `auth.SigninState` gains `Unavailable`, and the `signin` partial renders nothing for it.
- New apps read `RASTRILLO_SLUG` or `RASTRILLO_SLUG_FROM_HOST` at boot, and their README says how to deploy one as a tenant.

### Changed: `rastrillo budget size` skips generated Go files; lower or remove exemptions that no longer apply

`rastrillo budget size` skips Go files marked as generated, including `rastrillo_templates_gen.go` and generated files under `gen/`. A directory's count can fall, so an exemption in `.rastrillo/budgets.txt` can now fail the gate because it is too high, no longer needed, or for a directory with no Go files left to count. Run `rastrillo budget size` after upgrading, and lower or delete each exemption it names.

### Changed: `rastrillo new` writes actions on a route table, and its `make ci` runs `make code` and `make routes`

New apps get an exported `App`, a `New` constructor, and one `Routes` function in `routes.go`. Pages are actions, such as `func (app *App) home(visit *action.Visit)`, and answer with `visit.Render`. The `AGENTS.md` file lists the code rules. The `make ci` gate runs two new lanes: `make code` (`rastrillo budget code`) and `make routes` (`rastrillo routes --check`). Static files and the JSON API are mounted outside the page group, so the API gets no CSRF check or page middleware.

Existing apps do not change, and upgrading adds nothing to `make ci`. Follow these rules for new code. Leave working code as it is. To add the gates:

1. Run `rastrillo budget code --init` and commit `.rastrillo/code.txt`. It records the offences the code has today, so the gate fails only on new ones.
2. Add a `code` lane that runs `rastrillo budget code` to `make ci`, and a step for it if your CI runs steps.
3. Add a `routes` lane that runs `rastrillo routes --check` only once the app has a `Routes` function. Until then, `routes --check` fails because it cannot find one. It runs only on Linux and macOS, and refuses an app inside a Go workspace. Run it as `GOWORK=off rastrillo routes --check`.

What changed:

- `rastrillo new` writes `routes.go`. `New` takes the place of `App(...)`, with the same arguments in the same order.
- An `--auth=magic` app keeps its owned pages in a group behind `app.auth.RequireSession`, and its rows go through `app.owned(request)`.
- `manifest/README.md` mounts a manifest's generated screens in `Routes`.
- `SKILL.md` and `skill/` teach this shape.

### Changed: browser tests move to chromedp v0.21; port code built with `-tags browser`

chromedp rewrote its API around generics between v0.15 and v0.21, and `harness` follows it. An app's ordinary build and tests are unaffected; only its browser tests change.

To upgrade:

1. Update rastrillo. It requires chromedp v0.21.0 and cdproto v0.158.6. Run `go mod tidy` to update your app's dependency versions, including the newer `go-json-experiment/json` they need.
2. Port your browser tests with chromedp's [migration guide](https://github.com/chromedp/chromedp/blob/v0.21.0/docs/MIGRATION.md). Most changes take one of two shapes. A selector names its kind, so `chromedp.WaitVisible("#save", chromedp.ByQuery)` becomes `chromedp.WaitVisible(chromedp.CSS("#save"))`. An action returns its value, so `chromedp.Evaluate(script, &count)` becomes `count := harness.Evaluate[int](rig, script)`, or `harness.Into(&count, chromedp.Evaluate[int](script))` inside a longer `rig.Run`.
3. A new app's browser test needs no change: `rig.Run(chromedp.Navigate(rig.Origin + "/"))` still compiles.

What changed:

- `harness.Rig.Run` takes `chromedp.Action[chromedp.Void]` steps.
- New functions `harness.Read`, `harness.Evaluate` and `harness.Into` read values from the page. `Read` and `Evaluate` fail the test the way `Run` does.
- New function `harness.Listen` hands a tab's events over in the order the browser sent them, before the next command returns. chromedp's own `chromedp.Events` hands them over on another goroutine, often later, so use `Listen` to check that something did not happen.
- `chromedp.Evaluate` fails when a script returns `null` where Go expects a string, number, boolean or struct. It used to give the zero value. Return a fallback from the script, or ask for a pointer.
- chromedp starts Chromium over a pipe instead of a websocket, and needs only the standard library and cdproto, so `gobwas/ws`, `gobwas/httphead`, `gobwas/pool` and `chromedp/sysutil` leave your module.

### Added: `rastrillo routes` lists an app's routes, and `--check` finds an action no route mounts

New command `rastrillo routes` prints every route of the app: the method, the full path, the action and the guards, in the order they are registered. It does not start the app. It calls the app's `Routes` function with an empty `App` and a table that only records. Nothing is written into the app, and `go.mod` and `go.sum` stay as they are. With `--check` it also fails for each action no route mounts. A new app's `make ci` runs it as `make routes`. See [CLI](/docs/cli#rastrillo-routes).

It reads routes registered with the `action` package, which is new in this release. How `action` registers routes:

- Register every route in one function, `func Routes(routes *action.Routes, app *App)`, in a package under `internal/`. It must only register routes.
- Every path is the full path, inside a `Route` too. Inside `Route("/admin", ...)`, write `"/admin/tags"`, not `"/tags"`. A path that does not start with the prefix panics, and the message gives the full path to write.
- New type `action.Path`. Name a path once, register the route with it, and fill it with `For` to redirect: `visit.Redirect(tagPage.For(id))`.
- New function `action.NewRecorder`: a route table that records what you register and serves nothing.
- `action.Route` gains `Action`, the action's full name, such as `example.com/app/internal/app.(*App).tagRename`.
- `PathValue` gives back a value that `For` filled as it was given, even one with `/` or `%` in it.

You don't need to rewrite existing handlers: write new routes this way, and move old ones when you change them.

See [action](/docs/reference/action).

### Added: sign in with Microsoft Entra ID or Google Workspace

New package `oidc` signs people in through OpenID Connect into the same `sessions` as `password` and `auth`. The app lists the tenants and Workspace domains it accepts, and maps each verified identity to one of its own users with `Config.Admit`, which has no default. ID tokens are checked with the standard library alone: RS256 only, https only, and no refresh token is kept. It has not yet been tried against real Entra and Google tenants; `oidc/INTEROP.md` is the checklist for doing that. Under a base path it answers 404, like the other sign-in packages. See [oidc](/docs/reference/oidc).

- New method `sessions.Sessions.Signed` reports whether sessions run in Signed (hub) mode.

### Added: live pages; vendor `live.js` and re-copy `busy.js`

A live page updates when its data changes. After a write, call `Notify` with a topic. Each open page showing that topic fetches the changed part through its own URL, as that viewer. A form marked `data-live-form` updates the regions in the response without reloading the page. With scripts off, pages and forms work as before. Keep live pages off CARLOS routes that hibernate: an open stream keeps the instance awake. See [Live pages](/docs/live).

Run `rastrillo doctor --fix` to vendor `live.js` and re-copy `busy.js`. Every layout now links `live.js` after `busy.js`; add the tag to yours. It does nothing until a page opts in.

New catalog keys `rastrillo.ui.live.paused` and `rastrillo.ui.live.unconfirmed`. If you ship your own locale, add translations for them.

### Added: one call to render a live page, and updates at a time

`ui.Pages.Render` answers a page whole or as the regions a live page
asks for, in the order that keeps a flash message from being lost.
Your function builds the page data and is told whether to take the
flash. `live.Render` does the same for an app with its own template
map. The functions it is built from stay as they are.

`Hub.NotifyAt` updates open pages at a time rather than after a write,
for a post that goes live at its time. Call it at boot for each stored
future time and whenever a schedule changes.

### Added: `rastrillo/pdf`, a dependency-free PDF writer

Flow headings, paragraphs, field lists, tables and callouts onto a page and get deterministic bytes back. No sidecar, no headless browser, no system font: CARLOS ships an app as one binary, and there is nowhere on the platform to run any of those.

Tables paginate on their own and repeat their column headings on each page. `KeepTogether` keeps a heading on the same page as what follows it. `Produced` draws a closing line into the last page's footer, so it never ends up alone on a page of its own. An optional stamp overlays an approval mark on every page.

`Options.Size` sets the page size: `A4` (the default), `A3`, `A5`, `Letter`, `Legal`, `Tabloid`, or your own dimensions. `Options.Landscape` turns the page on its side, for a wide table. `Measure`, `Wrap` and `Encode` are exported for drawing onto something this package does not lay out, such as a blank form.

See [pdf](/docs/reference/pdf).

### Added: `money.Amount`, currency-checked arithmetic and `AllocateProRata`, in `money/v0.2.0`

`Amount` is a count of minor units in one currency. `Add`, `Sub` and `Cmp` refuse to mix currencies (`ErrCurrencyMismatch`). `Add`, `Sub` and `MulInt` return `ErrOverflow` instead of wrapping. `AllocateProRata` splits an amount by integer weights, such as share counts, into parts that always add up to the total: each part is rounded down, and the minor units left over go to the parts that lost most to rounding. See [money](/docs/reference/money).

### Fixed: a select list fixed or anchored out of a scrolling bar opens full height; re-vendor `select.js`

A searchable select in a toolbar that scrolls sideways opened to a list 10px tall when your stylesheet fixed the list to the screen or anchored it to its box. `select.js` took the toolbar for the edge of the room, although the toolbar does not cut such a list off. It now counts only the boxes that really cut the list off. A list positioned inside a scrolling box, as `tokens.css` places it, is still held to that box.

### Fixed: `crypto.MarshalKeypair` refuses a keypair it cannot store

`MarshalKeypair` now returns an error if a key is missing, the signing key is incomplete, or either key is not P-256. It used to panic or return data that `UnmarshalKeypair` rejected or read as a different key.

### Added: `data-rst-select-ceiling` keeps a select list out from under a sticky header; re-vendor `select.js`

Mark a header that stays pinned above your form with `data-rst-select-ceiling`, as you mark a bar below it with `data-rst-select-floor`. A list then never opens upward behind the header: when the header leaves less room above the field than there is below, the list opens down.

### Added: `rastrillo budget code` holds Go code to readable limits

New command `rastrillo budget code` holds a module's Go code to 80 columns, 400-line files, 40-line functions (15 for an action) and no single-letter names. Run it with `--init` once to record the offences the code already has in `.rastrillo/code.txt`. From then on a new offence fails, and records only go down: run it with `--lower` as the code improves. A record you add or raise on a branch needs a reason after its count. Rastrillo's own gate runs it as `make code`, and so does a new app's `make ci`. See [CLI](/docs/cli).

### Added: write an action as one function, with `action`

New package `action`. An action takes one `*action.Visit` and does four things with it: read the input, run one operation, answer a refusal, say what success looks like. `Visit` has a method for each step: `ReadForm`, `PathID`, `Render`, `Flash`, `Redirect`, and `Refused` or `RefusedShowing` to answer an error. `action.NewRoutes` mounts your actions on a chi router, and `List` returns the routes it mounted, with their guards, so a test can check them without serving a request. Nothing existing changes. See [action](/docs/reference/action).

## v0.29.1

Apps can now start on first boot with migrations, even when Litestream replicates their database.

### Fixed: migrations run on databases replicated by Litestream

Litestream adds `_litestream_seq` and `_litestream_lock` tables to databases it replicates. On an app's first boot, `migrate` treated those tables as extras during adoption and refused to start. A new database containing only Litestream's tables was also treated as non-empty, so its migrations did not run. The `migrate` package now ignores tables whose names start with `_litestream_`, as it already does for SQLite's `sqlite_` tables. Apps can now adopt existing databases and run migrations on new ones.

## v0.29.0

A JSON API with agents that act for a person, money in any currency, a colour-scheme switch, a new look for `day`, and sign-in without a database. The first seven sections change what an existing app does without a compile error: the JSON API, the colour-scheme switch, money, sign-in's return to the page, pagination, hand-edited migrations and `job-status`. Read them before you upgrade.

### Changed: a JSON API for every app, and agents that act for a person; run `rastrillo generate` and change code that reads `Actor`

A manifest resource can now be served as JSON at `/api/v1`. A person
makes a token for an agent on the app's token page, the agent calls the
API with it, and every call is recorded as "Claude for Paul". The pages
and the API call the same generated operation for each action, so both
follow one set of rules. See [JSON API](/docs/api) and
[Agents](/docs/agents).

To upgrade:

1. Run `rastrillo generate`. Commit `gen/` and the new `api/v1.json`.
2. If you copied a generated action into `actions/` to change it, copy
   the new generated file again and make your change again. Generated
   actions now call operations. `rastrillo generate --check` names an
   action that skips its operation.
3. Change code that reads `Actor.Human` or `Actor.Name`. Use `Subject`
   for the person and `Agent` for the agent acting for them.
4. Change code that compares an `eventlog` actor with `"human"`. New
   events say `user:<subject>`.
5. Add a `generate-check` target that runs
   `$(RASTRILLO) generate --check` to your Makefile, and add it to the
   `ci` target. If your app has `.amadan/ci.d/`, copy a new app's
   `45-generate-check` step into it.
6. Delete any `var Tool = rastrillo.Tool{...}` from your actions.
7. To serve the API, mount it as [JSON API](/docs/api#mounting-the-api)
   shows. To let tokens use a resource with no owner, allow them in
   your `Authorize`.

What changed:

- Removed: `rastrillo.Tool`, `rastrillo.ToolDef`, the old `rastrillo.Access` with `ToolRead` and `ToolWrite`, the generated `gen.Tools()`, and the `tools` package. No app used them, and a call through `tools.Dispatch` was refused by `csrf.Protect`, because it sent a POST with no `Origin`. `rastrillo generate` removes the old `gen/tools.go`, and `--check` no longer counts tools.
- `rastrillo.Actor` changes shape. `Human` and `Name` are gone. It now has `Subject`, `Agent`, `Credential`, `Access`, `Session` and `Harness`, and new methods `LogAttrs` and `IsToken`.
- `Actor.String()` changes, and so does what new `eventlog` rows store: `app`, `user:<subject>`, `user:<subject> token:<id>` or `agent:<name> for user:<subject> token:<id>`. Rows written before keep `human` and `agent:<name>`.
- `rastrillo.Ctx` gains `Authorize`, the app's one policy for who may do what. Nil means `op.DefaultPolicy`.
- Generated page actions now pass through `op.Check`, so page saves honour `Ctx.Authorize`. A page of a `scope = "user"` resource refuses a visitor who is not signed in.
- Generated mergeable store methods take the actor, and every event they append records it. Before, every event said `app`.
- Generated stores gain a query that writes a whole row back after a partial update, and a list query that pages by cursor.
- Generated page actions change shape: they read the form, call the operation, and render or redirect.
- Scaffolded apps' `make ci` runs `rastrillo generate --check`.
- New `rastrillo.Access` with `Read` and `Write`, and `rastrillo.Operation`. The zero `Access` is invalid, so a route that forgets to say is refused instead of read.
- New package `op`: the refusals `Invalid`, `NotFound`, `Forbidden` and `Conflict`, `Check` and `DefaultPolicy`, the input types `Opt`, `Nullable` and `Money`, and `Descriptor`.
- New package `api`: the `/api/v1` handler tree, its error shape, and `Decode`, `Write` and `Refuse` for a handler you write yourself.
- New package `apitoken`: personal tokens for a named agent, verified by SHA-256, and the token page's handlers. Add `apitoken.Schema` to `BootSchema`.
- New function `sessions.ActorFrom` gives the signed-in person as an `Actor`.
- New function `view.Refuse` answers an operation's refusal on a page: 404 for `op.NotFound` and 403 for `op.Forbidden`. Anything else is a 500, `op.Invalid` and `op.Conflict` included, so handle those before you call it.
- New template function `actor` and variable `ui.ActorName`, and new function `rastrillo.ActorPhrase`, write "Claude for Paul".
- New partials `actor`, which writes the same words in a span for a list cell or a detail row, and `api-tokens`, the token page's body from `apitoken.PageData`; see [Templates](/docs/templates#the-partials). `apitoken.Row` gains `Revoked` and `Expired`, `PageData` gains `Agents`, and `Token` gains `Actor()`.
- New catalog keys `rastrillo.ui.agent_for` and `rastrillo.ui.api_tokens_*`; a locale you ship yourself must translate them.
- New `[api]` table in a manifest: `expose = true` or `false` overrides the default, which puts `scope = "user"` resources on the API and keeps the rest off.
- `rastrillo generate` writes `gen/ops/<name>/` (one operation per action), `gen/api/<name>/doors.go` (the API handlers), `gen/api.go` (`APIRoutes` and `Operations`) and `gen/paritytest` (a test that runs one scenario through the pages and the API). Implement `paritytest.Fixture` to run it.
- `rastrillo generate` writes `api/v1.json` in every app with a `manifest/` directory. It refuses a change that would break an API client and leaves the file as it was; `--accept-breaking` rewrites it on purpose.
- `rastrillo generate` replaces a generated operation with your `ops/<name>/<op>.go`, and `--check` requires each exported function in it to begin with `op.Check`.
- `rastrillo generate --check` requires a hand-written action of a resource on the API to call its operation, or to say why not with `//rastrillo:page-only <reason>`.
- `rastrillo generate` refuses a filter whose query parameter would be `q`, `after` or `limit`, a field named like a money field's update flag (`PriceSet` beside a money field `Price`), and a resource whose name would clash with a name the generated operations already use (a resource named `pages`, for one). Rename it.
- The API logs one line for every request that reaches a handler, with the actor and the agent's session and harness.
- New apps get `internal/<app>/api.go`, which mounts the API, `tokens.go` and `templates/tokens.html` for the token page, and a `.gitleaks.toml` rule that finds the app's tokens in a commit.

### Changed: a colour-scheme switch in every shell, at `POST /_theme`; copy the `scheme` block into your layout to show it

Readers get Light, Dark and
System beside the language menu, with or without JavaScript. The
framework mounts `POST /_theme`, which stores the choice in the
`rastrillo_scheme` cookie and clears it for System; the layouts write
`data-theme` on `<html>` from it, so the first paint is right; and
`rastrillo.js` applies a choice in place. The switch picks the scheme
only; the theme stays the app's choice. An app with its own switch
keeps it: its own `/_theme` handler wins, and `Options.NoSchemeSwitch`
covers one the mux cannot see. To offer
the shipped one, copy the `scheme` block from the shipped layout into
yours (it sits beside the `locale` block) and take the new
`rastrillo.js`; an older `rastrillo.js` still posts the form.

- New partial `scheme-menu`, the colour-scheme switch; the `scheme` block in every shell but `stage` renders it.
- New field `ui.Localized.Scheme`, the scheme the cookie chose; `ui.ForRequest` fills it, and its `Return` now carries the locale prefix the request came in with, so a switch that redirects back lands on the same page.
- New functions `rastrillo.SchemeFrom` and `rastrillo.SchemeSwitchHandler`, and constants `SchemeCookie` and `SchemeSwitchPath`; `Serve` mounts the route unless the app's mux already handles the path.
- New option `Options.NoSchemeSwitch`, for an app whose router (chi, say) handles `/_theme` where the mux cannot see it.
- Both switchers now refuse a return path with a backslash or a control character anywhere, not only at its start; before, `/a/../\evil.example/` and a tab reached `Location` and left the site.
- New function `rastrillo.LocalePrefix`, the locale segment the middleware stripped from the path.
- `rastrillo.js` grew a section for the switch. With the rest of this release, its size cap rose from 16 KiB to 19 KiB.
- New catalog keys `rastrillo.ui.shell_scheme`, `scheme_light`, `scheme_dark` and `scheme_system`; a locale you ship yourself must translate them.

### Changed: money in any currency; run `rastrillo doctor`, and take a backup first if your app stores money

Money is now stored with its currency, and the locale data that formats it
comes from language packs.
1. Run `rastrillo doctor`. It lists every template and Go file the new
   template calls affect, and what to change in each. Run
   `rastrillo migrate-templates -write` on your templates, make the Go
   changes it lists, and run `rastrillo doctor` again until it reports
   nothing. Every app needs this step, whether it stores money or not.
2. Run the new version with `RASTRILLO_CHECK_CONFIG=1`. It checks the
   locale setup, prints what it found, and exits without opening the
   database. If it names a missing pack: generated apps run
   `rastrillo generate`; other apps add the import it names.
3. Add `currency = "EUR"`, or another ISO 4217 code, to every money
   resource's manifest. `rastrillo generate` refuses one without it.
   For each money resource with existing data, add `[legacy] currency`
   and `scale` to its manifest and run `rastrillo generate`. The app
   refuses to start without them.
4. If the app stores money: take a backup, stop every running copy,
   then start the new version. Never run old and new versions side by
   side. To go back, restore the backup. Older versions refuse to run against the upgraded database: each money column is replaced by `<name>_minor` and `<name>_currency`, and in apps that keep money in events the event log's payload column is renamed, so an old version finds a column missing and fails instead of saving wrong amounts.
5. Apps that store no money need no backup or stop-start beyond the
   template changes in step 1.

Money fields now accept amounts the way people type them: `US$ 5`,
`5 USD`, `1.284,50` on an English page. They still refuse another
currency, an amount that could mean two things, and extra decimals.
To keep the old, exact format for a field, set `Strict: true`.

- New package `currency` formats, seeds and parses money: an integer count of a currency's smallest unit with its ISO 4217 code, written in the reader's language from CLDR data.
- New packages `currency/replay` and `currency/sqlmoney` hold the rules generated stores use to replay money events and to upgrade and check SQL money columns.
- New package `locales` checks an app's languages at boot (`CheckConfig`), resolves a request's language to linked data with fallback (`Resolve`), and runs the configuration probe.
- New packages `locales/<lang>`, one per base language, link that language's CLDR money data when imported; `rastrillo generate` writes the ones an app needs to `gen/locales/packs.go`.
- New package `locales/modern` imports every language pack, for a tool that formats in any language.
- Generated money fields change shape: `Price int64` becomes `PriceMinor *int64` and `PriceCurrency *string`, in the model and in every `Params` struct. Update hand-written actions that read or set them.
- `form.Field` gains `Currency`, `Negative`, `Locale`, `LocaleEcho` and `Strict` for money fields, and `Stored`, the record's amount on an edit form.
- New type `form.MoneyInput` is what a money input shows: the text, its language, the currency and the seed.
- New function `form.SeedMoney` fills a money input from a stored amount, or from none.
- New method `(*form.Parsed).Minor` reads a money field's amount in its currency's minor units, and whether there is one.
- New method `(*form.Parsed).MoneyInput` gives back a money field's submitted text after a failed POST, or says to fill it from the record.
- New method `(*form.Parsed).ErrorArgs` holds the values each field's error message takes, for `Tf`.
- New type `ui.Pages`, built with `ui.NewPages`, parses an app's templates once at boot and renders every language and request from them, strict by default.
- New type `ui.Localizer` is one language's catalog and formatting locale: the `$L` every locale function now takes first.
- New type `ui.Localized` carries a page's localizer, switcher items and return path; embed it in a view struct.
- New function `ui.ForRequest` returns the `ui.Localized` for a request.
- New template functions: `money` writes an amount, `localizer` finds the page's `$L`, and `withL` passes it to a partial.
- New partial `field-money` draws a money input with its currency code in the label and three hidden inputs.
- New migration set `eventlog.MoneySchema` renames the event log's `payload` column to `payload_v2`, for an app whose events carry money; it takes about half a second per 200,000 events.
- New function `eventlog.UpgradeForMoney` applies `MoneySchema` with or without a migration ledger; generated apps call it from `gen.Boot`.
- New method `(*eventlog.Log).AppendChecked` appends an event only if a check on the stream's history passes, with no other write in between.
- New method `(*eventlog.Log).AppendUnder` appends an event to a stream named once the streams under a prefix have been read, with no other write in between.
- Fixed: two records created at the same time in a mergeable store could take the same id and merge into one. The id is now allocated under the same lock as the write.
- New error `replay.ErrCurrencyChange` matches an event refused because its field already holds another currency.
- `eventlog.Open` now fails when the event log table does not exist yet: apply `eventlog.Schema` first.
- Generated apps with manifest resources get `gen.Boot`, which upgrades and checks their money data, and `gen.Router` now takes its result.
- New function `rastrillo.ProbeConfig` runs the `RASTRILLO_CHECK_CONFIG=1` probe, for a `main` that calls neither `Run` nor `Resolve`.
- New function `rastrillo.FormatLocale` is the CLDR locale a request's amounts are written in.
- New method `(*rastrillo.Locales).Negotiate` picks a request's language without the middleware, for an error page.
- New functions `rastrillo.RetagOf` and `rastrillo.Retagged` list the codes the framework moved: Portuguese is now `pt-PT`, and `pt` addresses, cookies and catalogs keep working.
- New command `rastrillo migrate-templates` adds `$L` to an app's templates and lists what is left to do by hand.
- `rastrillo migrate-templates -write` changes a template only when the result is the original with the localizer added. If a rewrite would move or swap anything, such as two partial calls trading their data, it leaves the file as it was and says so.
- New flag `rastrillo new --locale` picks the one language a new app starts with.
- `rastrillo doctor` now checks templates and locales too, and exits 6 for templates in the old syntax and 7 for a locale configuration that would stop the app starting. It does not run your app. `rastrillo doctor --probe` also builds the app and runs it with `RASTRILLO_CHECK_CONFIG=1`, which runs your app's own code.
- Removed: `rastrillo generate --default-locale`. The default now comes from `default_locale` in `manifest/app.toml`.
- `rastrillo generate` now deletes files in `gen/` that an earlier run generated and this run does not. Keep files you edit by hand outside `gen/`. `rastrillo generate --check` names what a run would delete.
- `rastrillo generate` refuses a filter on a money field, because an amount means nothing without its currency. Remove the filter.
- `rastrillo generate` refuses a field named like a money field's generated fields, such as `PriceCurrency` beside a money field `Price`, and a field named `EventVersion` or `Now`. Rename the field.
- `rastrillo generate` refuses `currency` or `[legacy]` on a resource with no money field. Give a field `kind = "money"`, or remove the setting.
- `manifest/app.toml` must list the app's languages. `rastrillo generate` and `rastrillo doctor` refuse a file with no `locales` and say what to add. For an English-only app, delete the file instead.

### Changed: sign-in lands back on the page that asked for it; post `return_to` from your own sign-in page

`RequireSession` and `RequireFreshSession` now send a signed-out visitor to `SigninPath?return_to=<the page>`, and once they sign in they land back on that page. Before, they always landed on `SignedInPath`. The shipped sign-in screen carries the destination for you. If you render your own sign-in page, add a hidden `return_to` field set to `SigninState(r).ReturnTo` to each form, and use `SigninState(r).PasskeyFinish()` as the passkey button's finish URL. Without them, your visitors still land on `SignedInPath`.

### Changed: pagination fits one line on a phone; mark Previous and Next with `Rel`, and add `paginationItems` if you build your own FuncMap

Give the Previous item `"Rel" "prev"` and the Next item `"Rel" "next"`. On a phone or touch screen, those two become chevron buttons that still say Previous and Next to a screen reader, and the strip shows only the first page, the current page and the last, spread across one line: ‹ 1 … 4 … 9 ›. A strip without `Rel` renders as it did before. Apps made with `rastrillo new` get `Rel` when they regenerate their list pages.

The partial now calls a new template function, `paginationItems`. `ui.Funcs` includes it. If you build your own FuncMap without `ui.Funcs`, add it, or the partial fails to parse.

Chip styles in `tokens.css` now apply only to the strip's direct children. If your own markup nests a link deeper, move it up a level. Re-vendor `tokens.css`.

### Changed: `rastrillo generate` refuses a hand-edited `gen/store/<name>/migrations.go`; restore it, or write each statement as a string literal

`rastrillo generate` reads the statements a store has already released from its `gen/store/<name>/migrations.go`. If `Migrations` there is not a list of string literals, it cannot read them, so it stops and names the file. Restore the generated file, or write each statement as a string literal, then run `rastrillo generate` again. A mergeable store's file is read as before.

### Changed: `job-status` speaks the page's language; add `strong` if you build your own FuncMap

The partial's five sentences now come from the catalog, in the page's language. The job's name is still bold. In English, the progress after a running job's name now follows a colon instead of a dash.

The partial calls a new template function, `strong`. `ui.Funcs` includes it. If you build your own FuncMap without `ui.Funcs`, add it, or the partial fails to parse.

- New catalog keys `rastrillo.ui.job_running`, `job_running_progress`, `job_failed`, `job_failed_error` and `job_finished`; a locale you ship yourself must translate them.

### Added: `csrf.Exempt` lets a machine POST to a named path

A payment provider's webhook and a `carlos schedule` tick are POSTs with no `Sec-Fetch-Site`, `Origin` or `Referer`, so `csrf.Protect` refused them. `csrf.Protect(origin, csrf.Exempt("/stripe/webhook"))` now lets those exact paths through. The middleware checks nothing on an exempt path, so its handler must check its own credential, such as a webhook signature or `carlos.Tick`. A path matches only when it is exactly `r.URL.Path`, and `Exempt` panics on an empty or relative path. `Protect(origin)` calls compile and behave as before. See [csrf](/docs/reference/csrf#exempt).

### Changed: `day` looks different; run `rastrillo doctor --fix` to take the new look

The default theme now has a point of view: near-greyscale
neutrals with hairline borders, cobalt for anything that acts, 6px and
4px corners, and natural depth lit from above. Buttons are a touch proud
of the page and press in, then slowly lift; cards rest on the page; the
switch's knob is lit in both schemes; rows and menu items lift quietly
on hover. A new vendored script, `light.js`, lights the page from the
hour, puts a sheen under the pointer, and can be deleted for the still
design. `plain` and `signal` render as they did. An existing app keeps
its copies until `rastrillo doctor --fix` re-copies `tokens.css`,
`theme.css` and `rastrillo.js` and writes `light.js`; a theme of your
own keeps rendering as it did, because every new token is read through
a fallback that is today's value.

- New vendored file `light.js`, optional. `rastrillo doctor --fix` writes it; link it after `busy.js` in your layout, as the shipped shells do. To turn it off, delete the file, delete its tag, and name it in `vendoredIsMine` in the scaffold's `vendored_test.go`; `doctor` then lists it as yours, removed on purpose, and `--fix` leaves it alone. See [Templates](/docs/templates#the-light).
- New theme tokens, declared by every theme: the fills and their edges, the control face and borders, the depth tokens (`--rst-depth-hl`, `-contact`, `-ambient`, `-face`, `--rst-press-drop`), the switch's knob and track, the tints and the focus pair, the light's colours, the press strengths, and the title, heading, label and rail choices. See [Your app's design system](/docs/design-system).
- `tokens.css` registers `--rst-press` and reads every new token with a fallback to the old behaviour.
- `rastrillo.js` registers a passive `touchstart` listener so iOS applies `:active` on tap.
- A switch inside a toggle block's body now draws its own state, and a toggle block nested inside another no longer switches the outer one on or opens its body. Only pages with a switch or a block inside a block's body look different.
- A hovered row, media tile or rail item takes a scheme change on the next frame, as everything at rest already did. The hover tint rides two registered percentages, `--rst-hover` and `--rst-pressed`, instead of a background-colour transition; a theme of your own needs nothing.
- Hover tints and lifts on buttons, dropdown summaries, menu rows, options, locale and scheme buttons, linked rows, media tiles and the desktop rail items now sit behind `(hover: hover)`, in every theme, so a tap no longer leaves a tint behind on a touch screen. The phone index rows keep their tap tint on purpose.
- Sidebar and console rail items fade their hover over 0.2s, and linked rows and media tiles over 0.25s, in every theme.
- In `day`, overriding `--rst-accent` alone recolours everything: the primary button's fill, its hover and edges, the link hover, the soft ground, the hover and press tints, the focus edge and halo, a plain button's sheen and a card's lit rim are all derived from it in `day.css`. The fills take the accent's hue at day's own lightness, with the accent's chroma scaled and capped (`oklch(from var(--rst-accent) L C h)`): a grey accent gives a grey button, and the white label clears 4.5:1 for every hue, measured at twelve hues and three greys in both schemes. The rest are `color-mix()` shares of the accent. With the default accent each derived value lands within two units per channel of the hex it replaced, and the contrast rows that name them are recomputed. Relative colour needs Firefox 128, above the floor, so the fills and the soft ground are declared as day's cobalt and derived inside `@supports (color: oklch(from red l c h))`: an older engine keeps the cobalt button and loses only its following of the accent. `plain` and `signal` work as before: their fills (`--rst-accent-fill` and its `-hover`, `-edge` and `-edge-hover`) read `--rst-accent` and `--rst-accent-strong`, and every other new token reads the semantic token `tokens.css` read in its place before (`--rst-accent-soft` for the tints and the current nav item, `--rst-surface-2` for linked rows, `--rst-line-strong` for control borders, `--rst-tone-negative-fg` for the danger button, and so on), so an app that overrides those on `:root` still reaches what it reached before.
- A card's hairline is painted as a background layer. An app stylesheet that sets `background` on a card loses the hairline, and one that sets `background-color` paints under the face and shows nothing; set `--rst-surface` on the card instead, which also recolours the surfaces inside it.
- Dropdowns in a shell's tail, meaning the locale and scheme menus and any app dropdown placed there, wear no button face in `day`.
- The colour-scheme switch lands in one frame: `rastrillo.js` cancels running CSS transitions on a flip, so text and ground change together.
- Forced colours and print get their own blocks, in every theme: real borders, no shadows, filled buttons as outlined text.

### Added: `media-grid`, an image grid for an app's Images page; re-vendor `tokens.css`

`media-grid` draws one tile
per picture in an even 4:3 frame, so a tall screenshot and a wide
banner sit in one grid without stretching their tiles; a tall picture
shows its top, and `Fit "contain"` letterboxes a logo or a banner. The
name, a two-line description and a meta line sit under the frame. A
tile can link, carry the select checkbox a `bulk-bar` form collects,
and a `row-menu` kebab. One column on a phone; no JavaScript. Take the
new `tokens.css`.

- New partial `media-grid`; see [Templates](/docs/templates#the-partials).
- New catalog keys `rastrillo.ui.media_select` and `rastrillo.ui.no_description`; a locale you ship yourself must translate them.

### Added: `provision` creates tenant instances from your own app

The new `provision` package lets a home or a hub create instances through the CARLOS console, tell when each one is serving, publish a hub's path map, and check that each tenant's path reaches it. It keeps no records: your app writes them, following the rules on its reference page. Every tenant it creates must set `Options.NameInstance`.

- New package `provision`: `Console` with `Create`, `Instance` and `PublishPaths`; `NewLabel`; the probes `Ready`, `WaitReady`, `CheckRoute` and `WaitRouted`; and the errors to branch on, among them `ErrHostTaken`, `RetryError` and `ErrEmptyMap`.
- New package `provision/provisiontest`, a fake console and edge with the platform's own answers, for testing code that uses `provision`.
- New option `Options.NameInstance` names the instance on `GET /api/version` in the `Rastrillo-Host` header. It is off by default, because anyone can read the header.
- New function `carlos.Host`, the instance's platform hostname, and constant `carlos.HostHeader`, the header `NameInstance` names it in.

### Added: `rastrillo/objrec` keeps records in the object store

A central app can now keep its records in its object store instead of a
database. `Create` succeeds once per key, `Update` succeeds only against
the version you read, and `Mutate` re-reads and retries. It reads the same
`CARLOS_STORE_*` variables as `blobs`, under its own `records/` prefix.
`objrec.Dir` is the local stand-in for tests and development.

The SigV4 signer `blobs` used moved to `internal/sigv4` so both packages
share one copy. Nothing changes for an app that uses `blobs`.

### Added: sign-in without a database, with `auth.Config.Records`

Set `auth.Config.Records` to keep users and sign-in links in an `objrec` store instead of SQLite. The session becomes a signed cookie that lasts 15 minutes, renewed at `/_carlos/refresh` until the 30-day session ends. Apps on the same origin check it with the hub's public key and keep no sessions. Set `Blind` to store only a hash of each address in user records. A pending sign-in link still stores its address, encrypted with a key made from the instance key. This mode has no second factors. Nothing changes for an app that does not set it.

- New in `sessions`: `Config.Signed` and `Config.Now`; the `Signed` and `SigningKey` types; `NewSigningKey`, `ParseSigningKey` and `ParsePublicKeys`; `Sessions.Refresh` and `RefreshIfExpired`; `SignedLifetime` and `DefaultRefreshPath`; and `ErrSigned`, `ErrVerifyOnly` and `ErrNoUser`.
- New in `auth`: `Config.Records`, `Signed`, `Pepper` and `Blind`; the `User` type; `Auth.User`, `EndSessions`, `SignoutEverywhere` and `Refresh`; and `ErrRecords`.

### Added: `pow.RecordNonces`, a nonce store with no database

`pow.RecordNonces` keeps spent nonces in an `objrec` store, for a hub with no database. Pass the same store on every instance. Nothing changes for an app that does not set it.

### Added: `rastrillo session-key` prints a key for signed sessions

`rastrillo session-key <kid>` prints a new signing key for signed sessions: a `secret` line for the hub and a `public` line for its tenants. Nothing changes for an app that does not use it.

### Added: `auth.SendLink` sends a sign-in link from your code

`Begin` sends a sign-in link only from its form, and refuses a POST from a server. `SendLink(ctx, address, ipKey)` sends the same link from code, for a caller your app already trusts, such as another service passing on a sign-in request. It uses the same link, the same email and the same limits as the form. It checks no proof of work. Pass a fixed name for the channel as `ipKey`, such as `"relay"`, never an IP address the caller reports. The whole channel then shares one limit of 20 links per 15 minutes. A refusal comes back as `auth.ErrRateLimited` or `auth.ErrBadAddress`. Log it, and give the caller the same answer either way, so the answer says nothing about the address. See [Magic links](/docs/magic-links#sending-a-link-from-code).

### Added: `rastrillo new --auth=magic` starts an app with sign-in by email

`rastrillo new --auth=magic <name>` makes an app that signs people in with a link sent by email. You get the magic links plugin and its sign-in screen, with proof of work in front of it, a Sign in and Sign out control in the header, and an example page only a signed-in person can open. Rows belong to the signed-in address, through the `owned` seam in `auth.go`. Until you set `<APP>_SMTP_HOST` and `<APP>_SMTP_FROM`, each link is written to the log instead of sent. The app's own tests sign in through the emailed link, so `make ci` passes from the first commit. Without `--auth`, `rastrillo new` makes the same app as before. See [CLI](/docs/cli).

- New catalog keys `rastrillo.ui.account_signin` and `rastrillo.ui.account_signout`; a locale you ship yourself must translate them.

### Fixed: `rastrillo generate` finds the sqlc tool under Go 1.27

Under Go 1.27, `rastrillo generate` said the sqlc tool directive was missing from `go.mod` even when it was there, and stopped. Go 1.27 changed how `go tool` lists tools. Update rastrillo before you build an app with Go 1.27. Staticcheck v0.7.0 cannot read Go 1.27's packages and fails on every one, so a new app's Makefile now pins v0.8.2. In an app made earlier, change the `STATICCHECK` line in its Makefile to `honnef.co/go/tools/cmd/staticcheck@v0.8.2` before you move it to Go 1.27.

### Added: `rastrillo generate` warns when a resource becomes `scope = "user"`

Rows and records saved before the change have no owner, so once the app runs they are shown to nobody. `rastrillo generate` now says so, once, on the run that first sees the change. For a SQL store, give the rows owners in a migration of your own, made with `rastrillo migration new`. For a mergeable store, append an updated event that carries `owner` to each record's stream.

### Changed: a new app's `make ci` runs on Go 1.26.10; move your app's pin to match

`rastrillo new` now writes `export GOTOOLCHAIN = go1.26.10` in the Makefile, up from `go1.26.6`. Go 1.26.9 fixes advisories in `net/http`, `crypto/tls`, `html/template` and `net/textproto`, which govulncheck reports under `go1.26.6`. Go 1.26.10 stops trusting eight eMudhra intermediate certificates whose private keys were compromised. In an app made earlier, change the `GOTOOLCHAIN` line in its Makefile to `go1.26.10`.

### Changed: buttons come in an even scale, and Small is drawn smaller than its tap area; re-vendor `tokens.css`

Small is drawn 26px tall on a desktop and 32px on a phone, Default 34px and 44px, Large 42px and 52px. Small keeps the full tap area, 32px or 44px, through a margin above and below it, so a row holding a Small button is as tall as that area. The `--rst-target` floor is the tap area, not the drawn size. The buttons in `form-foot` and `confirm-form` are Large.

### Added: `anchor.js` keeps a dropdown's menu on the screen; copy it in and link it

Browsers without CSS anchor positioning cannot keep a menu on the screen with CSS alone. `anchor.js` does it for them, and does nothing where anchor positioning exists. Every layout links it. Copy `static/anchor.js` into your app and add its `<script>` tag, or leave it out if every browser you support has anchor positioning. `rastrillo doctor` reports it missing.

### Changed: a dropdown opens under its own button; re-vendor `tokens.css`

A dropdown is now as wide as its button, and its menu opens under it. Where neither anchor positioning nor `anchor.js` is available, it keeps the full width of its container, as before.

### Changed: a textarea grows with its text; re-vendor `tokens.css`

In browsers that support `field-sizing`, a textarea grows as you type, up to half the screen, then scrolls. There, `Rows` no longer sets its height. Elsewhere it stays a fixed box you can resize.

### Changed: a switch can be dragged, and `day` draws it larger; re-copy `rastrillo.js` and re-vendor `tokens.css`

Drag a switch's knob and it follows. Let go and it settles at the nearer end; from half way, it is on. A tap still toggles it, and a vertical swipe still scrolls the page. A toggle block's head drags the same way. In a right-to-left page the switch now mirrors. A disabled switch does not move, nor does one in a disabled fieldset.

In `day` the switch is larger: a 40×23 track with a 19px knob under a mouse, and 51×31 with a 27px knob on a touch screen or in a narrow window. The track sits in, the knob stands on a deeper dome that lifts on hover, and the on colour follows the knob as it moves. Six theme tokens set the sizes: `--rst-switch-w`, `-h`, `-knob` and their `-touch-` set. `--rst-shadow-knob-hover` sets the lift. `plain` and `signal` keep their switch, and a theme of your own keeps today's size and depth until it declares the tokens.

`tokens.css` registers `--rst-switch-p` and `--rst-switch-on`, which `rastrillo.js` writes as the knob moves. `rastrillo doctor --fix` re-copies both files, and `theme.css` with them.

### Changed: clicking into a combobox selects its value; re-copy `select.js`

Typing or Delete then replaces the whole value. A second click places the cursor.

### Fixed: a filter chip's remove link fills the chip's end; re-vendor `tokens.css`

The × now runs to the chip's edge, so its hover colour fills the end of the chip. Before, a gap after it made it look like a second, smaller button.

### Changed: a row menu sits at the trailing edge of whatever holds it

`rst-row-menu` now pushes itself to the end of its row, so its panel opens beside the kebab in every browser. Before, a browser that stretched the menu across its container opened the panel at the far edge. If you put a row menu anywhere but last in a toolbar of your own, it now moves to the end; wrap it, or put it last.

### Changed: every control is at least 32px on a desktop, and icons in controls are 16px; re-vendor `tokens.css`

A new token, `--rst-target`, sets the smallest size of a button, link, menu or field: 32px on a desktop with a mouse, and `--rst-tap` (44px) on a phone or touch screen. Before, only phones and touch screens had a floor, and desktop controls ran from 24px to 36px. A control's padding and border now count towards the floor, so on a phone a dropdown or Help button that measured 46px to 57px is now 44px. A desktop search box is 34px tall, with its input and clear link at 32px. Icons inside controls are now 16px and the open and close chevrons 12px; before, they followed the size of the text beside them. Re-vendor `tokens.css`, then check any toolbar or row of your own that was built around the old sizes.

### Changed: the phone header strip is 56px; re-vendor `tokens.css`

On a phone, the back strip, the index page's header and the topbar and console bars are 56px tall, with the 44px tap target centred inside. Before, they ranged from 44px to 73px. A new token, `--rst-shell-strip`, sets the height. A link to a heading still lands below the strip, because the page's scroll padding reads the same token.

### Changed: put "Use your email instead" inside `rst-signin-providers`

Make the link back to the email form the last child of `rst-signin-providers`. There it is as easy to tap as the provider buttons. An app that keeps the link after the list looks as it did before, with a link 19px tall.

### Fixed: the bulk bar's text stays on one line on a phone; re-vendor `tokens.css`

The bar keeps one row when everything fits. When it does not, the close button, the count and Actions share the first row, and "Select all" takes the second. The bulk-bar partial now wraps the count and the "Select all" link in `<span rst-bulkbar-selection>`. If you write the bar's markup yourself, add that span.

### Fixed: rows, lists, detail lists and tabs; re-vendor `tokens.css`

- A narrow row puts its status under its title, at a smaller size, so the title keeps the row's width.
- A list row's kebab sits at the trailing edge on a phone, and the name takes the space beside it.
- On a phone, a list title keeps `<bdi>`, `<em>` and an icon on one line with the rest of its text.
- On a phone, a textarea keeps its 5rem minimum height.
- On a phone, an icon in a menu item, a button or a row action has a space between it and its label again.
- A detail list's label lines up with the first line of its value.
- Segmented tabs leave a 16px gap above the block that follows them. If your tabs sit in a toolbar row, clear that margin there.

### Added: `carlos.InstanceKey`, the key CARLOS made for your app

On CARLOS, the platform will make an instance key before your app first starts and back it up. A key your app makes itself can be lost with the box before a backup carries it, leaving data nobody can read.

`carlos.InstanceKey(own)` returns your app's own key if it has one, then `$CARLOS_INSTANCE_KEY`. On CARLOS with neither, it returns `ErrNoInstanceKey`: don't start. Off CARLOS it returns `ErrNotOnCarlos`: load or make a key as before. Nothing changes until you call it.

### Added: a guide to writing an addon

[Writing an addon](/docs/writing-addons) helps you decide whether shared code belongs in rastrillo or in an addon. It says what an addon costs to keep, how to ask for a hook in rastrillo first, and what an addon's repository, gate, `SKILL.md`, module path and releases need. Read it before you start one. The old advice to serve an addon's `SKILL.md` at a URL is gone.

### Changed: the skill is a short core and topic files; update `AGENTS.md` in an app made earlier

`SKILL.md` is 7 KB, down from 32 KB. It covers what every task needs and names the file in `skill/` to read before each kind of work: sign-in, screens, partials, design, forms, data, background work and the CLI. `skill/partials.md` lists every partial and the keys its template reads; keys a Go helper reads for it are in the template's own comment. A new app's `AGENTS.md` gives the exact command for its own copy of the skill. An app made earlier still points at the module cache, where an older copy can wait: replace everything above `## Layout` in its `AGENTS.md` with what `rastrillo new` writes now.

## v0.28.0

A sign-in screen with proof of work in front of it, a phone layout for every shell, and new packages for timing, spreadsheet exports, background work, tests and authenticator apps. The first three sections change what an existing app does without a compile error: read them before you upgrade.

### Changed: an emailed sign-in link opens a Sign in button; mount `auth.Verify` on POST as well as GET

Mail-security gateways, such as Microsoft Defender's Safe Links and Proofpoint URL Defense, open every link in an incoming email before the recipient does. `GET /auth/verify` used to sign in on sight, so behind such a gateway the link was spent before the person clicked it, and they were told it had expired.

Opening the link now spends nothing. It shows a page with one button, Sign in, which posts the link back. That post signs in, runs `Authorize`, and answers a used or unknown link with `?err=expired` as before. It is same-origin checked like `Begin`.

To upgrade:

1. Add the POST route. Without it the Sign in button gets a 405 and nobody signs in.

   ```go
   r.Get("/auth/verify", a.Verify)
   r.Post("/auth/verify", a.Verify) // new
   ```

2. With `SigninScreen` on, set `auth.Config.RenderConfirm` to your sign-in page's handler. `SigninState` answers the new `StepConfirm` there, and the `signin` partial draws the button in your layout and language. Without it you get a plain English page.
3. Tests that sign in by GETting the link must now post its token, with same-origin evidence, to the link's path.

New: `Config.RenderConfirm`, `ConfirmPageData`, `StepConfirm`, `SigninState.Confirm`, and the `rastrillo.ui.signin_confirm_submit` string in all twelve languages. See [Magic links](/docs/magic-links#link-scanners-eat-magic-links).

### Changed — times are stored in UTC, in SQLite's layout, and read back in UTC; back-fill old rows for SQL date maths

`db.Open` now opens SQLite with `_time_format=sqlite&_timezone=UTC`.

**Layout.** A `time.Time` is written as `2026-09-30 11:03:07.457+00:00`.
Before, the driver wrote Go's `time.Time.String()`:
`2026-09-30 11:03:07.457 +0000 UTC`, and for a bare `time.Now()` that an
app assigns itself, a monotonic-clock reading after that, `m=+6980.25`.
SQLite's own date functions cannot read that. `julianday`, `date` and
`strftime` returned NULL for every row, so raw SQL doing date arithmetic
silently got nothing back. A time in a bare numeric zone (`+0100`, as
`mail.ParseDate` returns) was also written in a form that failed to scan
back into a `time.Time`.

**Zone.** Every time is converted to UTC before it is written, whatever
zone it carries. Before, only GORM's own stamps were UTC (`NowFunc` is
`time.Now().UTC()`). A `time.Now()` on a machine not in UTC, or a parsed
Date header's `+0900`, was stored in its own zone. SQL that compares
stored times as text (`WHERE at < ?`, `ORDER BY at`) agrees with the
instants only while every row is in one zone.

**Reading back.** Every time now comes back in `time.UTC`, where before
it came back in `time.Local` or a fixed zone. The instant is the same,
and on a machine that runs in UTC nothing prints differently. On a
machine that does not, code that formats a time from the database
without calling `.In(loc)` or `.Local()` now prints it in UTC. Convert
before you format.

Rows written before this keep scanning into a `time.Time`, because the
driver reads both layouts. Until you rewrite them, SQL date functions
return NULL for them, and text comparison against new rows is right only
where both are UTC and only to the second. If your app does SQL date
maths or compares times in SQL, rewrite the old rows once, in a
migration, with these two statements for each `DATETIME` column you
own. The first takes the old layout to the new one and keeps its zone.
The second takes every time not in UTC to UTC:

```sql
UPDATE t SET c = substr(c, 1, instr(substr(c, 12), ' ') + 10)
       || substr(c, instr(substr(c, 12), ' ') + 12, 3) || ':'
       || substr(c, instr(substr(c, 12), ' ') + 15, 2)
 WHERE c GLOB '????-??-?? ??:??:??* [+-][0-9][0-9][0-9][0-9] *';

UPDATE t SET c = strftime('%Y-%m-%d %H:%M:%S', substr(c, 1, 19) || substr(c, -6))
       || substr(c, 20, length(c) - 25) || '+00:00'
 WHERE c GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]'
   AND substr(c, -6) <> '+00:00';
```

Each row ends up with exactly the text the driver now writes for the
same instant. No digit of the fraction is lost. The second statement
converts the whole seconds on their own and puts the fraction back as
it was, because `strftime` rounds to the millisecond and would carry
`.9999999` into the next second.

### Fixed: `KeymailServers: []string{}` now means no server, ever — a behaviour change for anyone already passing it

`auth.Config.KeymailServers` is meant to be nil for "any delegated server" (the default) and non-nil for a closed allowlist. But `keymailServers` read `len(list) == 0` rather than `list == nil`, so a non-nil *empty* slice silently fell back to "any server" too — continuation.go's own predicate already checked `a.servers == nil`, not `len() == 0`; only the parser disagreed with it. An app with no real keymail federation partners had no way to say so. Sign-in still looked up the domain's `_keymail` delegation, then made an HTTPS request to `.well-known/keymail` on the server it named, or on the domain itself when it named none. A server that accepts the TCP connection but never answers costs the classifier's full 5s timeout, and the classifier remembers that "not keymail" answer for only a minute, so in a quiet app the wait comes back on nearly every sign-in from that domain.

`KeymailServers: []string{}` now means none: the classifier never performs a delegation lookup or an HTTPS probe for any address, and sign-in is plain magic-link only. **If your app already sets `KeymailServers` to a dynamically-built slice that can come out empty** (filtered from an env var, say) and relied on empty meaning "any server", it now means "no server" instead — pin it to `nil` explicitly if "any server" is what you want when the list is empty.

### Changed: the sidebar's person moves into a profile menu; re-vendor `tokens.css` and `shell.js`

In `sidebar` and `console`, who is signed in now sits on a profile button: at the foot of the rail on a desktop, opening upward, and at the top right of the index on a phone. It opens one menu with their name and email, the language choices and your account links. The phone index's heading is your app's name (`brand`), smaller than before.

Put the avatar, name and email in the new `profile` block and keep only the links in `account`. An `account` block that still holds the person shows up inside the menu instead, and `rastrillo doctor` tells you when yours does. Re-copy `tokens.css` and `shell.js` with `rastrillo doctor --fix`.

The design-system gallery now links its stylesheets and scripts by content-hashed names, so a deploy can no longer pair new pages with an old cached stylesheet.

### Added: `data-rst-class` on a searchable select's option styles its row

Put classes on an option with `data-rst-class` and its row in the list wears them, as does the closed box while that option is picked. Typing in the box takes them off, so a search reads in the box's own style. Tito uses it to show each font in a font menu set in that font. Re-vendor `select.js` to get it; an option without the attribute renders as before.

### Added: `Sessions.FromContext`, a session lookup the caller's context can cancel

`Sessions.FromContext(ctx, r)` bounds database session lookup by the caller's context, including waiting for a connection. Existing `From(r)` behavior is unchanged.

### Added: `auth.Config.Refused`, so a verified-but-not-admitted address gets your page

A first factor that verified for an address `Authorize` refuses used to end on a bare-text 403, "This address is verified but not admitted here.". Set `Refused` to answer it yourself — your sign-in page with an error and a way to use a different address. Nil keeps the old answer. Oficina's apps hit this with Keymail sign-in, where a non-member reaches Keymail before admission is asked.

### Changed: sign-in and sign-up are behind `pow` by default, and `pow`'s API is new; wire a Guard or set `ProofOff`, and re-vendor `busy.js`

**`auth.New` and `password.New` now refuse to start until you choose.** Set `Proof` to a `*pow.Guard`, or set `ProofOff`. With neither, `New` returns `ErrProofUnset`. With a Guard, `auth.Begin`, `password.Signin` and `password.Signup` refuse any post without a solved challenge before they send mail, look up a domain, hash a password or spend any rate budget. Those forms then need JavaScript.

To upgrade:

1. Merge `pow.Schema` into the set you pass to `migrate.Apply`, and apply it before `pow.New`, which checks that the table is there (`ErrNoSchema`).
2. Serve `pow.Assets()` behind `rastrillo.NewAssets`, and build one Guard from your stored instance key, `pow.SQLNonces(writer)` and the two script URLs. For sign-in, use `Difficulty: 16` and `MinAge: 500 * time.Millisecond`. Sweep the Guard from a `background.Group` loop.
3. Pass the Guard as `auth.Config.Proof` and `password.Config.Proof`, or set `ProofOff` on either.
4. Render `.Proof` in your password templates: `.Proof.Attrs` on the form, `.Proof.Fields` inside it, `.Proof.Script` once on the page, and `"Proof" .Proof` to `form-foot`. The shipped sign-in screen already does this for `auth`. A sign-in page of your own renders `SigninState(r).Proof` the same way and shows `?err=check`.
5. Run `rastrillo doctor --fix` to re-vendor `busy.js`. The new copy leaves a form `pow` protects to `pow`, and drops a held submit as soon as the visitor starts to navigate away, not when the next page arrives. An old copy can hold a protected form's submit a second time and leave it unable to send.
6. Tests that post to these forms either set `ProofOff`, or fetch the page, solve it with `powtest.Fill` and wait out `MinAge` before posting.

A sign-in page left open across the deploy posts no challenge. Its visitor sees "Your browser couldn't finish a security check. Try again." once, and gets in on the second try. The new messages are in all twelve languages.

`pow` itself has a new shape. Nothing outside rastrillo is known to import it, but if your app does:

- `Issue(now)` is `Form(now, scope)`, and every token is sealed to the scope you pass. `Challenge.FormAttrs(workerURL)` is `Form.Attrs()`, beside `Form.Script`, `Form.StatusLine` and `Form.NeedsScript`. `Config.ScriptURL` and `Config.WorkerURL` are required unless `Difficulty` is `NoProof` (`ErrNoAssets`).
- `Check(r, binding) (Reason, bool)` is now `Admit(r, pow.Want{Scope: ...})` followed by `adm.Commit(ctx, tx)` in your transaction, so a validation error no longer burns the token. `Check(r, pow.Want{...})` is both at once, for a handler that redirects. Both return an `Admission`.
- Work is no longer bound to an input unless you set `Config.Bind`.
- The form fields changed: `pow_issued_at` is gone, and forms carry `pow_scope`, `pow_issued` and `pow_expires` (milliseconds) and `pow_flags`. The seal changed with them, so a challenge rendered by the old version is refused.
- `ReasonNonceSpent` (`nonce_spent`) is now `ReasonSpent` (`spent`). New reasons: `ReasonMissing`, `ReasonAttempts` and `ReasonBusy`.
- `NonceStore` gains `Spent` and `Ready`, and `Spend` takes the caller's transaction. `pow.Schema`'s second migration recreates `pow_spent_nonces` with a millisecond `expires_ms` column, dropping any rows in it.
- New: `NoProof`, `FollowOn`, `Recovery` and `Admission.Recovered`, `Guard.Verify` and `Parent` for requests made on a form's behalf, the `pow/powtest` package, and `init` and `whenSolved` exported from `pow.js`.

See [pow](/docs/reference/pow), [Magic links](/docs/magic-links#the-front-door) and [Passwords](/docs/passwords#the-front-door).

### Fixed: a link to a heading on a phone no longer lands under the back control

On a sidebar or console content page, the back control stays pinned at the top of a phone screen, and a link to a heading scrolled that heading underneath it. Re-copy `tokens.css` with `rastrillo doctor --fix`.

### Added: budgets for directory size, test time and screen time

A new app's `make ci` now holds each directory to 5,000 lines of code and
8,000 of tests (`make budget`), each test package to 10 seconds (`make
test`), and every GET screen to 150ms to first byte and a cold start to
500ms (`make perf`). The timing budgets fail only on CI. Exceptions go in
`.rastrillo/budgets.txt`, each with a reason. There is a new `budget`
package, a new `perf/perftest` package, and a new `rastrillo budget`
command. [Testing](/docs/testing) explains all of it.

The scaffold also changed: tests copy a migrated `dbtest` template
instead of migrating, every example test runs in parallel, `perf`'s
middleware is mounted by default, and `App` is split into `Router` and
`Mux`, with a new `Configure` that `main.go` calls.

Apps scaffolded earlier keep their old gate. To adopt the budgets, follow
"Adopting the budgets in an existing app" in [Testing](/docs/testing).

### Changed: a new app's `make ci` runs govulncheck and gitleaks, on a pinned Go

`rastrillo new` now adds `govulncheck` and `gitleaks` to `make ci`, as `.amadan/ci.d` steps 26 and 27, and the Makefile exports `GOTOOLCHAIN` so the gate and `make release` run on one named Go release, fetched on first use. Both tools go through `go run` at the versions rastrillo's own gate uses. Apps scaffolded earlier keep their old gate; to add these, put this in the Makefile and add `govulncheck gitleaks` to the `ci:` line after `staticcheck`:

```make
export GOTOOLCHAIN = go1.26.6

GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.8.0
govulncheck:
	go run $(GOVULNCHECK) ./...

GITLEAKS := github.com/zricethezav/gitleaks/v8@v8.30.1
gitleaks:
	go run $(GITLEAKS) git --no-banner --redact .
```

On an older app the first govulncheck run reports whatever its code can already reach; the standard-library findings go away with the pinned Go alone. Rastrillo's own `make ci` runs both too.

### Changed: phones get 16px type and 44px targets, sidebar shells an index and a back control; re-vendor `tokens.css`, add `shell.js` and `shell.css`, and update your layout

Until it takes this release's `tokens.css`, an app zooms in on every form on a phone. Upgrade the module, then run `rastrillo doctor --fix`: it re-copies `tokens.css` and adds `shell.js` and `shell.css`.

On a phone or a narrow window, text is one step bigger (16px body text) and controls are at least 44px; on a 320px screen calendar days narrow to about 41px wide. Desktops change in a few places: a list row is clickable across its width and its focus ring goes round the whole row, a row with no link no longer lights up on hover, a row's checkbox has a 24px target, and a form button in a row's menu has a little more room at its end.

The sidebar shell has no menu button on a phone, and neither does the console's navigation rail: the index page lists the sections, and every other page has a back control. Mark your index with `{{define "view"}}index{{end}}` and give other pages an `up` block; see "Upgrading" in the [templates guide](/docs/templates). Old layouts keep working, and `rastrillo doctor` tells you when yours is one. The topbar's and console's Menu button opens a card over the page that closes on a tap outside it or Escape.

New: the `row-menu` partial, `Menu` on `list-row-action`, `--rst-col-menu`, `ui.ShellJS` and `ui.ShellCSS`, `rastrillo.SpeculationRulesPath` and `Options.NoSpeculationRules`. In this release's sidebar and console layouts, `Serve` prerenders the navigation by default.

Watch for three things. A row control made from a `<div>` with a click handler is now under the row's link; use a real button or link. A template of yours called `view` or `up` clashes with the new blocks; rename it. And once you move to the new layouts, a page linked from the navigation may be prerendered: its scripts run before anyone sees it, so a script that changes something as the page opens must wait until `document.prerendering` is false.

### Changed: a new app's `make ci` runs staticcheck

`rastrillo new` now gives an app a `staticcheck` target, runs it from `make ci`, and adds a `.amadan/ci.d/25-staticcheck` step. It goes through `go run` at the version rastrillo's own gate uses, so nothing needs installing. Apps scaffolded earlier keep their old gate; to add it, put this in the Makefile and add `staticcheck` to the `ci:` line:

```make
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.7.0
staticcheck:
	go run $(STATICCHECK) -tags browser ./...
```

A first run on an older app may report findings its gate never looked for. Rastrillo's own `make ci` runs staticcheck too.

### Fixed: a date button that opens the browser's panel claims no popup

Without calendar.js on the page, `datetime.js`'s date button hands over
to the browser's own picker. It still said `aria-haspopup="listbox"` and
`aria-expanded="false"`, and nothing ever set it to true, so a screen
reader announced a collapsed list box that never opened. Only the popups
`datetime.js` draws itself carry those attributes now: the calendar grid
(`dialog`) and a time field's clock (`listbox`). This changes
`datetime.js`, a vendored asset: run `rastrillo doctor --fix` to re-copy
it.

### Changed: the sign-in email says how long its link lasts

`auth`'s magic-link email said the link "expires shortly", keymaildev's
default, while the sign-in pages in front of it said 15 minutes. The
default body now says "It works once and expires in 15 minutes." Any app
that relies on `auth` without a `Body` sends this new wording.

- `auth.LinkTTL` (15 minutes) is the link's lifetime. `New` now sets it
  on the flow itself instead of inheriting signin's default, so the
  number on the page can't drift from the link.
- `auth.Config.Body func(link string) string` writes the email around
  the link, so an app can name itself ("Here’s your link to sign in to
  Docs: …"). Nil sends `auth.DefaultBody`.

### Added: `rastrillo doctor` finds an app still on the old module path

An app that imports `github.com/carlosframework/rastrillo` is stuck at
v0.23.0 and gets no fix released since. Nothing told it: its vendored
test checks against the same old module, and `go get ...@upgrade` fails
with a module-path error. Five of six Oficina apps were in this state a
month after the iOS zoom fix shipped.

Run a current `doctor` against your app:

```sh
go run amadan.net/rastrillo/rastrillo/cmd/rastrillo@latest doctor
```

If the app is on the old path, it says so, prints the steps to move it
and exits 5. `--fix` refuses until the app has moved. The steps are also
in [the CLI reference](/docs/cli#an-app-on-the-old-module-path). They
replace the v0.25.0 note below, which missed apps that require both
paths.

### Added — a web address field that does not care about `https://`

`ui` ships a `field-url` partial, and `form` a `URL` kind to read it with. A person can type `example.com`, `www.Example.com/` or `http://example.com/pricing`, and you store an http or https address with a lowercase host. The field is a text input with the URL keyboard, because browsers refuse `example.com` in `<input type="url">`.

`form.URL` refuses any scheme but http and https, a username or password in the address, a host with no dot, and whitespace. It reports the catalog keys `rastrillo.ui.url_invalid` and `rastrillo.ui.url_credentials`, so wrap the error in `T` as you do for dates. `form.NormaliseURL` does the same work outside `Parse`.

To show a stored address, the new `displayURL` and `safeHref` template functions (`form.DisplayURL` and `form.SafeHref`) give you the address without its scheme and a link target that is `""` for anything not http or https. `form.URLKey` tells you when two addresses are the same site. The `field` partial also takes `Inputmode` now, to pick a phone keyboard without the validation a `Type` brings.

Nothing to re-vendor: the partial and the functions come from the module.

### Added — a sign-in screen, and a browser that remembers how you got in; re-vendor `tokens.css`

`ui` ships a sign-in screen: the `signin` and `signin-title` partials, and a `stage` shell to put them in, with a generated backdrop (`stageArt`) you can replace. It asks for an address and then does the right thing for it, whether that is an emailed link or Keymail. It offers a one-tap to someone coming back, a passkey button where you have passkeys, and plain words for every problem. Every string is in all twelve languages.

Turn it on with `auth.Config.SigninScreen`, render the page from `auth.SigninState` and `PrepareSigninResponse`, and mount `auth.Forget`. With it on, a keymail sign-in stays on your page, so the default CSP's `form-action 'self'` needs no widening. See [Magic links](/docs/magic-links#use-the-shipped-screen-or-your-own).

Also new: `auth.AnswerAsSent`, for an admission check in front of `Begin`; `auth.Config.KeymailServers`, to trust only the keymail servers you list; `BeginPath`, `ForgetPath` and `Remember` on `auth.Config`; `passkey.Config.Remember` and `passkey.JS()`, the passkey button's script; the `lastsignin` package; `QuietError` on the `field` partial; `ID` and `Focus` on the `callout` partial; and the `opt` and `Tbdi` template functions.

An app that leaves `SigninScreen` off sees no change: no new cookie, and `Begin` and `Callback` answer as before. `KeymailServers`, if you set it, applies either way. Turning the screen on turns on the keymail continuation and remembering together; set `Remember` to false to keep the screen and stop remembering.

The screen's styles are in `tokens.css`, which your app has its own copy of. Run `rastrillo doctor --fix` to take the new one.

### Changed — the busy rule is `busy.js`, and its spinner shows for at least 650ms; vendor it and link it

The busy rule moved out of `rastrillo.js` into its own vendored file,
`static/busy.js`, and every layout links it after the shim. **An app
that re-vendors `rastrillo.js` without adding `busy.js` loses the busy
rule**: vendor `busy.js` (`rastrillo doctor --fix`) and add
`<script defer src="{{asset "static/busy.js"}}"></script>` after the
shim in your layout.

The spinner now shows for at least 650ms: a submit is held until 650ms
after the click and then sent, with the clicked button's name and value.
Leaving the page during the hold drops the submit, rather than sending
it when the visitor comes Back. Only a submit whose button is showing the spinner is
held; a script's `requestSubmit()` with no submitter, or an opted-out
button, goes at once — pass the button (`requestSubmit(button)`) to get
the spinner. A script that handles a submit itself
still cancels it in a form or document listener, as before; the hold
leaves a cancelled submit alone.

### Changed — a busy button's spinner takes the place of its label; re-vendor `tokens.css`

While a form is sending, its submit button now shows a spinner in place
of its label, instead of a spinner before it. The button keeps its
width, so nothing next to it moves, and a screen reader still reads the
label. A button with `data-busy-label` still shows its busy text beside
the spinner. With reduced motion or forced colours turned on, the label
stays and the spinner sits beside it, as before. A button your own
script marks `aria-busy` without the spinner keeps its label.

The date picker's and calendar's muted text asked for a colour token
that does not exist, so it drew in full-strength text colour. It now
uses `--rst-text-muted`.

Both changes are in `tokens.css`, which your app has its own copy of.
Run `rastrillo doctor --fix` to take the new one.

### Added — `rastrillo/perf`, request timing and budgets

`perf.Middleware` adds a `Server-Timing` header to every response, and logs a
warning when a GET takes longer than its budget to reach its first byte: 150ms,
or 500ms for the first request after start-up. `perf.Span` times the parts of a
request, and a `Recorder` keeps recent requests for per-route p50 and p95.
Mount it in `Options.Wrap`. See [perf](/docs/reference/perf).

### Changed — `select.js` ranks what you type; re-vendor it

The searchable select now puts the row someone meant first, treats a required
select's blank as a prompt rather than an answer, and keeps pace with fast
typing. `<option>` can carry `data-rst-terms`, `data-rst-first`,
`data-rst-name`, `data-rst-desc`, `data-rst-short`, `data-rst-lead` and
`data-rst-prompt`, and an `<hr>` draws a divider; all are optional. Run
`rastrillo doctor --fix` to take the new `select.js`. If you added a locale of
your own, give it `rastrillo.ui.select_no_matches`, or `generate --check`
fails. See [Templates](/docs/templates).

### Added — `rastrillo/table` and `rastrillo/xlsx`, for spreadsheet exports

`table.Serve` sends one table as a CSV or XLSX download. Every CSV cell goes
through `table.Guard`, so a cell that starts with `=` or another formula
character opens as text, not as a formula. `xlsx` reads and writes workbooks of
plain strings with the standard library alone. See
[table](/docs/reference/table) and [xlsx](/docs/reference/xlsx).

### Added — `rastrillo/background`, and `Options.Background`

`background.Group` keeps track of work your app starts and nobody waits for:
`Go`, `After` and `Loop`. `Stop` refuses new work, cancels pending timers and
waits for running work. Set `Options.Background` and `Serve` stops the group
before it closes the database, so a send still in flight does not fail with
"sql: database is closed". `background.Untracked` finds any `go` statement or
`time.AfterFunc` that bypasses the group. See
[background](/docs/reference/background).

### Added — `rastrillo/nodetest`, running Node from a Go test

`nodetest.Run` runs a Node script and fails the test with its full output if
the script fails. With no `node` on your PATH the test skips, unless
`RASTRILLO_TEST_REQUIRE_NODE` is set, when it fails. Rastrillo's `make ci` now
sets it, so running `make ci` needs Node. See
[nodetest](/docs/reference/nodetest).

### Added — `rastrillo/clientip`, and a sign-in limit per visitor behind a proxy

`clientip.From` returns the address a request came from, trusting only the last
`hops` elements of `X-Forwarded-For`: the ones your own proxies added.
`auth.Config.TrustedProxyHops` uses it for the per-IP sign-in limit. Leave it
unset and it is 1 on CARLOS, so each visitor behind the edge gets their own
limit, and 0 anywhere else, which keeps today's behaviour. A value you set
always wins. `carlos.Running` reports whether the app was started by CARLOS.
See [clientip](/docs/reference/clientip).

### Added — `rastrillo/dbtest`, a migrated database per test

`dbtest.FromSet` migrates one template per test binary, and `Open` or `Path`
gives each test its own copy. A test then pays for a file copy instead of the
whole schema: Tito Go measured 207ms per test before and 2.5ms after. It does
not need GORM. See [dbtest](/docs/reference/dbtest).

### Changed — a Go migration takes the pinned connection, not a `*gorm.DB`

`migrate.Migration.Fn` is now `func(ctx context.Context, tx migrate.Tx) error`.
`tx` is the same pinned connection, inside the same transaction as the
migration's ledger row, so a failure still rolls both back. A migration written
against GORM keeps its body and wraps it:

```go
Fn: gormfn.Fn(func(g *gorm.DB) error { ... }),   // amadan.net/rastrillo/rastrillo/migrate/gormfn
```

`migrate.Generate` and `migrate.Change` move to `migrate/modeldiff`; the CLI is
their only caller. `migrate.Apply` now takes anything with a `Writer() *sql.DB`
method. `*db.DB` has one, so existing calls compile unchanged, and an app that
opens its own SQLite passes `migrate.Pool(writer)`.

The point of the change: `migrate`, and with it `pow`, `sessions`, `blobs`,
`jobs`, `eventlog`, `auth`, `password`, `passkey`, `totp`, `secondfactor` and
`vault`, no longer link GORM. An app that keeps its data in plain SQL can use
them without taking on an ORM. `make gorm-free` keeps it that way.

### Changed — `passkey.Config.ConfirmPath` and `Handlers.Gate` are gone; the half-session moved

The pending half-session between a first factor and a passkey, and the
recovery codes that were its escape hatch, now live in `rastrillo/secondfactor`
so a second factor of a different kind can complete the same half-session. An
app wiring the Gate changes three lines:

```go
g, _ := secondfactor.New(secondfactor.Config{Sessions: sess, DB: writer, Origin: origin})
pk, _ := passkey.New(passkey.Config{ /* ..., */ Gate: g})   // ConfirmPath is gone
g.Add(pk)
au, _ := auth.New(auth.Config{ /* ..., */ SecondFactor: g.Hold})   // was pk.Gate
```

`pk.RegenerateRecoveryCodes`, `pk.RecoveryCodesRemaining` and `pk.SignInRecovery`
are `g.`'s now, and the confirm page defaults to `/signin/confirm` rather than
`/passkey/confirm`. The pending cookie is renamed, so a sign-in in flight across
the upgrade starts again from the first factor.

**Merge `secondfactor.Schema` after `passkey.Schema`.** Its second migration is
a Go migration that copies every recovery code out of `passkey_recovery_codes`
and drops that table and `passkey_pending`. Merged before, it finds nothing to
copy on a fresh database and leaves passkey's frozen first migration to
recreate two tables nothing reads; on a deployed database the order does not
matter, because passkey's migration already ran. The codes people printed
survive either way.

### Added — `rastrillo/totp`, an authenticator-app second factor

RFC 6238 exactly as every authenticator app defaults to it, on the same two
seams as `passkey`: `SignIn` completes the gate's half-session, `StepUp` makes
a stale session fresh. Enrolment is `Begin` (key, otpauth URI, QR as inline
SVG), `Confirm` (the factor is live only once a code proves the scan) and
`Disable`, with `Pending` to redraw an unconfirmed enrolment on a GET. Secrets are sealed under `Config.Key` before they reach the
database; a verified step is spent and never accepted twice; a wrong sign-in
code is a `secondfactor` strike, five per half-session. Every endpoint is a
form POST, so a confirm page built on it works with JavaScript off. One new
dependency, `github.com/skip2/go-qrcode`, for the QR.

`secondfactor.Gate.Hold` is also callable from app code with a method of its
own — hold `"device"` for a remembered browser, and a passkey alone gets the
person back in, minting `"device+passkey"`.

## v0.27.0

Stricter security headers, and a new package for passing a signed-in identity
between origins. The first section can change how an existing app looks: read
it before you upgrade.

### Changed — the default CSP blocks inline styles

The baseline `style-src` no longer includes `'unsafe-inline'`. The browser now
drops any `style` attribute or `<style>` block in your templates, with no
error on the page. Move those styles into your stylesheet. To keep them
working while you do, set `Options.CSP` with `'unsafe-inline'` back in
`style-src`.

The list grid is where most apps will see it:
`<div rst-card style="--rst-cols: …">` falls back to one column. Give the card
a class and set `--rst-cols` in your stylesheet instead.

pow's honeypot still uses an inline style, and the baseline allows it by its
hash. If you set `Options.CSP`, add `'unsafe-hashes'` and
`pow.HoneypotStyleHash` to your `style-src`, or the trap field shows on your
public forms.

### Added — `Strict-Transport-Security` on every response

Every response now carries `Strict-Transport-Security: max-age=31536000`, with
no `includeSubDomains` or `preload`. Browsers ignore it over plain HTTP, so
local development is unaffected. To change it, set your own header in a
handler or `Options.Wrap`.

### Added — `rastrillo/assertion`, passing an identity between origins

`assertion.NewVerifier` checks a signed assertion from one exact HTTPS origin
to another: signature, issuer, audience, key, claims and expiry. Replay
prevention and session creation stay in your app. See
[assertion](/docs/reference/assertion).

### Added — aviso and two client kits in the addons directory

The [addons](/docs/addons) page now lists aviso for Web Push, the PWA kit for
installation and an offline fallback, and the native kit for Swift components
and an Apple companion app. Each is its own module with its own skill. The
framework imports none of them.

## v0.26.0

Two new subsystems — a front door for public forms, and mail that can go to a
list — and a UI pass that changes markup your app has a frozen copy of. Read
the first two sections if you have an app scaffolded before this release.

### Changed — re-vendor your CSS, and add calendar.js

`rastrillo new` writes `tokens.css`, `theme.css` and the framework's scripts
into your app's `static/` once, and they are yours from that moment. Nothing
in the framework rewrites them. This release changes all of them, so an app
that does not re-vendor gets the new partials rendering against last
release's stylesheet: buttons at the wrong size, a stat band with no rules, a
calendar that never opens.

`rastrillo doctor` reports the difference. The vendored set is now six files
rather than five — **`calendar.js` is new**, and a date field whose app does
not serve it falls back to the browser's own picker, which is the control
this release replaced.

The examples are apps like any other and got this exact trap during
development: `examples/blog` and `examples/tickets` pin their copies with a
test, and both went red. Worth knowing that the root `go test ./...` says
nothing about it — `examples/` are separate modules with a `replace` back to
the checkout, so they are not in the root gate at all.

### Changed — `--rst-meter-fill` is gone, and two partials changed element

`meter` had been named after an element it did not use since it shipped. It
is a native `<meter>` now, and `job-status` draws a native `<progress>` when
you give it the new optional `Percent`. The span-and-`<i>` markup underneath
both is gone, along with the `--rst-meter-fill` custom property: an app that
set it is now setting nothing, silently, which is why a test asserts the
property is no longer written rather than only that the new markup is. If
your CSS reaches inside either partial, it is reaching at nothing.

What the change buys is narrower than it sounds: machine-readability and the
right element for a scalar measurement, not accessibility. The bar keeps
`aria-hidden` and stays decoration over authoritative text, because a meter
named "412 / 500" beside the text "412 / 500" announces everything twice.

One limit stated rather than smoothed over: styling either element needs
separate `-webkit-` and `-moz-` rules that cannot be merged, because a
selector list containing a pseudo-element an engine does not know is invalid
as a whole in that engine. This project drives Chromium, so the WebKit/Blink
path is measured and **the Firefox path is written from the spec and
unverified**.

### Changed — a form's buttons are bigger, and `mail` now honours its context

`rst-btn` had one size — the size a page-header action wants, which reads as
a skinny bar stretched across a form column. There is a size scale now,
composing with the variant (`rst-btn="primary lg"`), and `form-foot` and
`confirm-form` emit `lg` for their buttons. A test asserting the old markup
will fail; that is what it is for. The one submit that stays at the default
step is the sticky save bar, which is chrome pinned to the viewport.

`mail.Sender.Send` took a `context.Context` and discarded it, because
`net/smtp.SendMail` cannot be given one and dials with no deadline at all. It
is honoured now, and a call whose context carries no deadline of its own is
bounded at 30 seconds. An app that relied on a send blocking indefinitely
will see it stop; that was never a behaviour worth relying on — a wedged
relay blocking a caller is long enough to hold SQLite's single writer.
Messages also carry a `Date` header now, which RFC 5322 requires and nothing
here was sending.

### Added — `rastrillo/pow`, a front door for a public form

A proof of work bound to what the visitor typed, an HMAC-sealed challenge, a
single-use nonce and a honeypot, with the browser half shipped alongside the
Go half that verifies it.

```go
g, _ := pow.New(pow.Config{InstanceKey: key, Nonces: pow.SQLNonces(d.Writer())})
c := g.Issue(time.Now())          // render c.Fields() and c.FormAttrs(workerURL)
reason, ok := g.Check(r, address) // on POST, before anything that writes
```

The binding is the point: an unbound challenge is solved once and replayed
against every address in a list, so it costs an attacker one solve in total.
Bound, it costs one per address, which is the axis a bulk signup attack
scales along.

Unlike the rest of the framework's browser code, `pow`'s modules are **served
from the module rather than vendored** — `rastrillo.NewAssets(pow.Assets())`.
Vendoring is right for a stylesheet somebody should edit and wrong for a file
that must agree byte for byte with the verifier it is checked against. A
browser test runs the shipped solver in a real Chromium and checks its
answers in Go, because a disagreement between the two fails silently, in the
browser, for whichever addresses happen to hit it.

Extracted from `movement` at the point a second app needed the same thing.

### Added — mail to a list

`mail.ListMessage` and `mail.SendList` add a closed, validated header set:
`List-Id`, `List-Unsubscribe` with the `List-Unsubscribe-Post` that makes it
RFC 8058 one-click, `Message-Id` and `Reply-To`. That first pair is the
difference between a reader leaving your list and a reader pressing "report
spam", and the second button damages the sending domain for every other app
on it.

Closed rather than a `map[string]string`, because a header bag hands the
caller a second `From` and a `Bcc`, and turns the injection guard from a
property of the package into something every caller has to remember.
`mail.Sender` is untouched, so signin's Mailer still matches it.

`mail.IsConfigured` answers whether a `Sender` will really deliver.
`mail.Logged` returns `nil` from `Send`, which is right for a magic link on a
dev box and wrong for a mailing — run a list against it and you record
several hundred deliveries that never happened, and write several hundred
subscriber addresses into the log in plaintext on the way.

### Added — the date field draws its own calendar

The button on a date field called `showPicker()`, which cannot be styled to
match the page, has no panel at all on some engines, and — measured — opens
without moving focus, so the pick was swallowed by a focus guard. Choosing a
date did nothing.

`ui/calendar.js` draws a real one: six weeks as a `<table>` under a
`role="grid"`, one day in the tab order, arrows for days and weeks, Page for
months, Shift+Page for years, and a right-to-left page swaps the horizontal
arrows. It knows no month names, weekday names or first-day-of-the-week —
all three come from `Intl` for the page's `lang`. It is a separate script
behind `window.rastrilloCalendar`, so an app serving one and not the other
still has a working field.

Natural-language parsing gained completion in the same pass: "5j" is not a
date, but 5 January, 5 June and 5 July are three, nearest first, each written
out before anyone commits it. The grammar is exactly as strict as it was.

### Added — smaller things

**The primary input.** `field-text` and `field` take `Primary`
(`rst-input="primary"`), so a form's headline field stops looking like
furniture. This needed `DESIGN.md`'s Weight-Not-Size rule changed rather than
worked around: the rule governs chrome, and a title input is the opposite
case.

**The stat band**, with a delta whose sign is not carried by colour alone.

**Semantic elements.** `detail-list` takes an optional `DateTime` beside
`Value`, so a moment renders as `<time>` and an identifier does not. The list
row's name cell is wrapped in `<bdi>` — in an English row, an Arabic name
followed by "· 09:12" drew the time to the *left* of the name it belongs to.

**`form.Error` carries a catalog key.** `form.ParseCents` returned hardcoded
English in a framework shipping twelve locales, and named a currency the
framework does not store. The key sits beside the message, so a caller with a
translator renders the reader's language and one without prints the English.
Recorded rather than fixed: `FormatCents` still writes US dollars and knows
no locales.

**The numbers ruling**, now in `DESIGN.md`, `SKILL.md` and `templates.md`: a
quantity is grouped for the reader's locale, an identifier never is. Order
4471, not order 4,471.

**The design-system gallery** gains a Screens tier (five ways in, with the
password screen carrying a warning, because we do not recommend passwords)
and a Formats page for the four tags no partial will ever hold — `<address>`,
`<abbr>`, `<data>` and `<output>`.

### Fixed — two mobile zooms, and a browser floor that was drifting

Mobile Safari zooms the page when it focuses a control whose text is under
16px, and `tokens.css`'s base type is 14px on purpose. Text-entry controls
come back up to 16px under `@media (pointer: coarse)` and stay 14px under a
mouse. A second tap on a button landed as double-tap-to-zoom rather than a
click; `touch-action: manipulation` drops that gesture on interactive
elements only. `user-scalable=no` would have bought the same quiet by taking
pinch-zoom from everyone, which fails WCAG 1.4.4, and is not used.
`initial-scale=1` is dropped from the four shells and the examples — the 2010
iPhone rotation bug it existed for is long fixed.

The CSS floor is a rolling bar now (a feature is fair game once it has been
in all three engines about a year) with a test that fails nine months after
the recorded review date. It fails rather than warns: a warning on a release
evening is a thing you scroll past.

### Changed — where the work happens

`main` had drifted, because `AGENTS.md` told agents to open a pull request
and squash-merge it, and this project has neither. Work lands on
[amadan](https://amadan.net/rastrillo/rastrillo), where a branch *is* the
review, and GitHub is a mirror. A squash rewrites the commits, so the
ancestry check that decides a branch is merged answers no — which is how
three pieces of `SKILL.md` sat on the mirror for days looking landed while
origin's `main` had never seen one of their commits. Two Makefile targets
make that failure loud; neither is in `make ci`, because a runner must not
push.

`SKILL.md`'s budget moved to 30,000 bytes — a change of regime rather than
another notch, recorded in `skillmd_test.go`. `PRODUCT.md` and `DESIGN.md`
are new: the product record and the incumbent visual system, the latter
derived from `tokens.css` rather than from intentions.

## v0.25.0

Written after the fact. This release was tagged without a prep commit, so it
had no entry here and did not bump the scaffold's fallback version — see the
Fixed note below.

### Changed — the module path moved

rastrillo's repository is now `amadan.net/rastrillo/rastrillo`, and so is its
module path. An app pinning the old `github.com/carlosframework/rastrillo`
keeps building against the version it already has; to move, rewrite the path
in `go.mod` and in every import, then `go mod tidy`.

Note that v0.24.0 was prepared but never tagged, under either path. The
release before this one is v0.23.0.

### Fixed — a dev-built CLI scaffolded an unbuildable app

`rastrillo new` writes the framework version into the app's `go.mod`. A CLI
installed with `go install ...@vX.Y.Z` reads that from its own build info, but
one built from a checkout has no tag to read and falls back to a constant —
and the constant still said `v0.24.0`, a version that was never tagged. So a
scaffold from any local build failed on the first command it prints:

```
go: amadan.net/rastrillo/rastrillo@v0.24.0: reading .../go.mod at revision
  v0.24.0: unknown revision v0.24.0
```

The constant now tracks the newest tag, and two tests hold it there: one
compares it against this file's newest heading, the other against the newest
`v*` tag in the checkout. Between them a release cut without a prep commit —
which is exactly how this happened — turns the gate red.

## v0.24.0

### Fixed — read this one if you have an app scaffolded before v0.24.0

**A freshly scaffolded app failed its own `make ci`**, on the first run, before
a line of app code existed:

```
missing go.sum entry for module providing package github.com/BurntSushi/toml
  (imported by amadan.net/rastrillo/rastrillo/internal/manifest)
```

The `migration-check` target runs the CLI as `go run` from inside the app
module, so the CLI's whole package graph resolves against the app's `go.sum`.
Nothing an app imports reaches `internal/manifest`'s TOML parser, so
`go mod tidy` prunes it: a dependency that is real at `go run` time and
invisible at tidy time. The scaffolded `go.mod` now declares the CLI as a
`tool`, which is what makes tidy record it. One indirect requirement, two
`go.sum` lines — `cmd/rastrillo` does not drag in sqlc.

**Apps scaffolded before this release keep the broken `go.mod`.** Their
`make ci` fails the same way. Add the line to yours:

```
tool amadan.net/rastrillo/rastrillo/cmd/rastrillo
```

then `go mod tidy`. (`go get github.com/BurntSushi/toml` also clears it, but
names a dependency you do not use and will drift again the next time the CLI
grows one.)

Worth recording why this shipped at all. The suite *does* scaffold an app and
run `make migration-check` — but under `GOFLAGS=-mod=mod`, which the sandbox
environment sets so tests can work against a local module cache. Under
`-mod=mod` a missing `go.sum` entry is not an error: `go run` writes the
requirement into `go.mod` and carries on. So the step passed here for exactly
as long as it failed for everyone else, who runs the default `-mod=readonly`.
That step now runs `-mod=readonly` explicitly.

Reported by the Docs team.

### Added

**`auth.Config.SubjectFor`**, for an app that must not store a readable email
address at rest. `rastrillo/auth` minted every session with the verified
address as its subject, with no way to configure it away — so the address
landed in the `sessions` table and in everything keyed off the subject:
passkey credentials, challenges, pending enrollments, recovery codes. An app
whose guarantee is that publishing its database teaches an attacker nothing
could not use the family default for identity, which is the one surface where
it most wanted to.

`SubjectFor` maps the verified address to whatever the app wants the session
keyed by — an HMAC under a pepper it holds, a row id from its own directory.
Nil is exactly the previous behaviour.

Three things to know before setting it. `Authorize` still receives the real
address, because admission answers a question about an address. `Identity`
(`auth.From`, `sessions.Current`) then carries the remapped value in its
`Address` field, which is the trade being made. And an error refuses the
sign-in rather than falling back to the address — writing one is the failure
the hook exists to prevent.

It does not make the plugin server-blind on its own: `auth_links` still holds
the address at rest between sending a magic link and its click, because the
link has to survive a restart. Sealing that store is separate work.

Reported by the Oficina home team.

### Changed

**`SKILL.md` is 1,619 bytes smaller**, and says the same things. Five blocks
whose detail a documentation page already carried — the date and time field
kinds, the password plugin's configuration, the jobs handlers' mount paths,
`doctor`'s exit codes, and the shipped locale list — are now one sentence plus
their page, which is the delegation the file already promised ("rare traps get
one sentence plus a page") and had stopped doing. Every trap stayed inline, by
the rule that a block stays if getting it wrong is silent and moves to its page
if you would look it up anyway. No API changed, and the size budget did not
move.

## v0.23.0

### Fixed — read this one if you ran `rastrillo markup --fix` on v0.22.0

<!-- markup-spelling: old-spelling begin — this entry's subject IS the old
     spelling, so it names it. The gate that would otherwise flag it has the
     same blind spot as the bug the entry describes: prose about markup read
     as markup. -->

**`rastrillo markup --fix` rewrote Markdown as well as markup.** A sentence in
your documentation reading `` `class="rst-box"` `` became `` `rst-box` `` — which
destroys the explanation and leaves a diff that looks correct. If you ran it,
check `git log -p -- '*.md'` from your v0.22.0 bump before trusting those pages.

<!-- markup-spelling: old-spelling end -->

The files most likely to be hit are the ones that *teach* the class-versus-attribute
distinction, so the damage lands where the explanation lives. In this repository the
tool would have rewritten the documentation of the codemod itself, the table
recording the `rst-form-foot` rename, a correct use of `class` for a utility, and
eleven of the fifty-one design documents under `docs/superpowers/`.

`.md` is no longer scanned. A Markdown file has no markup to migrate; it has
discussion of markup, and the costs are asymmetric — an example left unmigrated is
stale, visible and harmless, while a rewritten explanation is destroyed, invisible
and plausible.

Reported by the Sheets team after upgrading.

### Fixed

**Every scaffolded app reported `dev` from `GET /api/version`, forever.** The
scaffolded `make release` built with `-ldflags="-s -w"` and no `-X`, so
`rastrillo.BuildVersion` kept its default in every binary the framework has ever
produced — while `serve.go` said the version was stamped at build time, "see
`cmd/rastrillo`". It now stamps from `git describe --tags --always --dirty`, and
refuses to build rather than shipping an empty or `-dirty` version.

This is worse than a missing version string, because of what `/api/version` is for.
`x-carlos-version` reports the release the platform believes it *adopted*; `/api/version`
reports what the process actually *running* on the instance says it is. Those are two
different facts, and only the second can tell you a process was never recycled onto a new
release. An app answering `dev` cannot supply that fact at all — so the one endpoint that
could detect a stale process is silent on every app this framework has scaffolded.

That failure has been seen: a deploy reported `live` over a process that had never been
recycled, caught only because that app's binary *was* stamped and its two answers
disagreed. A scaffolded app could not have produced that disagreement.

**Apps scaffolded before this release keep the old target.** Re-scaffold, or copy the
`VERSION` line and the `version-check` target into your Makefile. `make build` is
unchanged and still does not stamp: the compile check is not a build.

Reported by the Sheets team.

**`rastrillo markup` exited 3 on a clean tree.** The escaped-markup note ignored
fenced `old-spelling` regions, so a repository that had correctly fenced its
discussion of the old spelling could never get a green run. A report mode that
always reports is one people stop reading — which is how the `--fix` above gets
run without a second look.

**`rastrillo markup` read `<style>` inside Go comments and string literals** as an
app's stylesheet, so roughly a hundred lines of unrelated code could be reported
as selectors to change. It now scans only real string literals, via `go/scanner`.

**The design-system gallery's preview frames were unreadable on a phone.** A
1200px-wide desktop rendering was scaled to fit a phone column, which made most
previews an 18px sliver — present, and invisible. The opening view now follows the
width of the space the preview actually has rather than the width of the window,
and a desktop rendering that would fall below legibility pans instead of shrinking.

### Added

**A colour engine in `ui`**, for apps that need to generate colours rather than
pick them: `Pair` for a fill with matching ink, `Wash` for a fill that keeps the
ink a caller already has, and `Allocate` for assigning distinguishable hues to a
set of keys. Every result clears WCAG 2.2 AA by construction, and the offered set
is proven against every background it can be rendered on. Built with Sheets and
Docs, whose requirements changed the design more than once.
