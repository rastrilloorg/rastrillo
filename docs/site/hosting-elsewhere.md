# 🤖 Hosting elsewhere

A Rastrillo app is one static Go binary, a SQLite file and, if it
stores files, an S3-compatible bucket. Anything that keeps one process
running and gives it a persistent disk for the SQLite file can host it:
a server of your own, a container platform, a Kubernetes cluster. The
binary is the same one CARLOS runs, and it needs no code changes.

[Deploying](/docs/deploying) covers CARLOS. This page covers
everywhere else.

## What CARLOS did that you now do

On CARLOS the platform handles these. Elsewhere, each is yours to set
up or go without:

- **TLS.** A reverse proxy in front, or your host's own.
- **Backups.** Without continuous replication, the database lives on
  one disk.
- **The app's address and key**, set as environment variables.
- **Email**, through an SMTP relay.
- **File storage**, in a bucket you provide.
- **Schedules**, from cron or your host's scheduler.

Some CARLOS features do not come with the app: hibernation,
`carlos logs`, edge analytics, the edge's protection and rate limits,
canaries and channels. Your host may offer its own. Without
hibernation the process stays up, so [background jobs](/docs/jobs) run
until the next restart or deploy.
Try a change on a second copy of the app, with its own port and
database, before you replace the live binary.

## Where the app listens

`rastrillo.Resolve` and `rastrillo.Serve` pick the first of these
that applies:

1. A socket systemd hands over (`LISTEN_FDS`).
2. `-socket path`, a unix socket.
3. `-addr host:port`, or `Options.Addr` set in `main.go`.
4. `:$PORT`, when the `PORT` variable is set. Hosts such as Render and
   Railway set it.
5. `:8080`.

`PORT` must be a number from 1 to 65535. Anything else stops the app
with an error that names the value, rather than leaving it on 8080
where the host's health check would never find it. `PORT` is ignored
when an earlier rule applies, so `-addr` always wins. A `PORT` in your
own shell moves `go run .` too.

`:$PORT` and `:8080` listen on every interface, which is right inside a
container. On a server with a proxy in front, pass
`-addr 127.0.0.1:8080` so the app is not reachable around the proxy.

`-db path` names the database file. When systemd sets
`$STATE_DIRECTORY`, Rastrillo resolves a relative path inside it.

Point the host's health check at `GET /healthz`. On SIGTERM the app
stops accepting requests and waits up to 10 seconds for open ones to
finish.

## Connection limits

The app has at most 4,096 connections open at once, or twice your live
hub's `MaxStreams` when that is more. Your own `Options.MaxConnections`
replaces that number. It is never more than seven eighths of the open
file limit. When the app is full, it closes the connection that has been
idle longest. If none is idle, it closes the connection whose request
has been arriving longest. When seven eighths of the connections have a
request at work, a new request gets a 503 with "This app is busy. Try
again in a moment." `/healthz` still answers.

- Behind a proxy, set `Options.MaxConnections` higher than the number of
  connections your proxy opens to the app, idle ones included.
- Each open [live page](/docs/live) keeps one connection. For more than
  1,000 at once, raise `MaxStreams` in the app's `live.Config`, and
  check the open file limit: `LimitNOFILE` in a systemd unit, or
  `ulimit -n`.
- All visitors count together. To limit one visitor, use your proxy.

If no part of an upload arrives for about 20 seconds, the request ends
and the client must send the upload again.
[`MaxConnections`](/docs/reference/rastrillo#options) has the details.

## Environment variables

`<APP>` is the app's Go package name in capitals, as `main.go` reads
it: an app called `notes` reads `NOTES_ORIGIN`.

| Variable | What it is | When it is unset |
|---|---|---|
| `<APP>_ORIGIN` | The public `https://` address. The CSRF check and emailed sign-in links use it. | `http://localhost:8080`, with a warning. Emailed links point there, and the CSRF check compares posts with the wrong address. |
| `<APP>_INSTANCE_KEY` | A long random secret, for apps with sign-in. Keep it out of the repository. | A new key at every start, so pending sign-in links stop working after a restart. |
| `<APP>_TRUSTED_PROXY_HOPS` | How many proxies stand in front of an app with sign-in, your host's included, usually 1. | 0: the sign-in limits and the live pages' stream limit count every visitor as the proxy. |
| `<APP>_SMTP_HOST`, `<APP>_SMTP_FROM` | Your SMTP relay and the sender address. Both are required to send. | Mail is written to the log, not sent, and its text, sign-in links included, is left out: only `rastrillo dev` on loopback shows it. Nobody can sign in by emailed link, so set these before the app goes live. |
| `<APP>_SMTP_PORT`, `<APP>_SMTP_USER`, `<APP>_SMTP_PASS` | The relay's port, username and password. | |
| `<APP>_SMTP_PLAINTEXT` | Set to `1` to send without TLS to a relay on a network you trust. | A relay other than `localhost` must offer STARTTLS, or mail to it fails. |
| `CARLOS_STORE_BUCKET`, `_REGION`, `_ENDPOINT`, `_ACCESS_KEY`, `_SECRET_KEY` | Your S3-compatible bucket, for an app that stores files with [`blobs.S3FromEnv`](/docs/reference/blobs). | No bucket: `S3FromEnv` returns no store. |
| `CARLOS_ADMIN_TOKEN` | A long random secret that scheduled calls send as a bearer token. | `carlos.Tick` refuses every call. |

The `CARLOS_` names stay the same off CARLOS.

If a proxy stands in front of an app with sign-in, set
`<APP>_TRUSTED_PROXY_HOPS` to the number of proxies, usually 1. Count
your host's proxies too: a container platform or a Kubernetes Ingress
counts as one, even if you run no proxies yourself. Check how many
addresses your host adds to `X-Forwarded-For`. Without it, the sign-in
limits count every visitor as the proxy, so one visitor can pause
sign-in for everyone, and all visitors together get one visitor's share
of streams from the live hub. Never set it higher than the number of
proxies really there: the app would then trust an address the visitor
typed. If the app's `auth.go` does not read the variable, set
`TrustedProxyHops` to the same number in its `auth.Config` and
`signin.Config` instead. Check `Router` on its own: if its
`live.Config` has no `Viewer`, add `Viewer: live.ViewerByAddress(n)`.

## Work on a clock

On CARLOS the platform calls the app's scheduled paths. Elsewhere, cron
or a systemd timer does, with the admin token as the bearer:

```sh
curl -fsS -X POST \
  -H "Authorization: Bearer $CARLOS_ADMIN_TOKEN" \
  https://myapp.example.com/jobs/sync
```

The handler is the same one: guarded by `carlos.Tick` and exempt from
the CSRF check with `csrf.Exempt`, as
[Deploying](/docs/deploying#work-on-a-clock) shows. Give the cron job
the same token the app has.

`carlos.ScheduleAt` returns `carlos.ErrNotOnCarlos` off CARLOS. For
one-off work, store what is due as rows, and have a regular tick handle
the ones whose time has come.

## A plain server

Build for the server's processor (most are x86) with the scaffold's
Makefile, which stamps the version from git, so commit first:

```sh
make release RELEASE_GOARCH=amd64
```

Copy `releases/myapp-linux-amd64` to the server as
`/usr/local/bin/myapp`, then run it as a systemd service:

```text
# /etc/systemd/system/myapp.service
[Unit]
Description=myapp
After=network-online.target

[Service]
User=myapp
ExecStart=/usr/local/bin/myapp -addr 127.0.0.1:8080 -db myapp.db
EnvironmentFile=/etc/myapp/env
StateDirectory=myapp
StateDirectoryMode=0700
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

`StateDirectory` makes `/var/lib/myapp`, and the relative `-db` puts
the database there. `StateDirectoryMode=0700` keeps the directory for
the app's user only. Without it, every user on the server can look
inside. Add this line to services you set up earlier too, because every
user may be able to read their database files. `/etc/myapp/env` holds
the variables above, one `NAME=value` a line, readable only by root.

The app listens on loopback here, but it does not run under
`rastrillo dev`, so it never writes a sign-in link to the journal.
Never set `RASTRILLO_DEV` on a deployed app: with it, loopback is
treated as a developer's machine. If it has sign-in,
put the SMTP variables in `/etc/myapp/env` before it starts. Without
them, sign-in links are not sent, so nobody can sign in with one.

For socket activation, let systemd hold the port instead. Drop `-addr`
from `ExecStart` and add a socket unit. A restart then queues new
connections rather than refusing them:

```text
# /etc/systemd/system/myapp.socket
[Socket]
ListenStream=127.0.0.1:8080

[Install]
WantedBy=sockets.target
```

Put a proxy in front for TLS. Caddy fetches and renews the certificate
itself:

```text
myapp.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

For backups, run [Litestream](https://litestream.io) as its own service,
replicating `/var/lib/myapp/myapp.db` to a bucket. Rastrillo opens
SQLite in WAL mode, which Litestream needs. Its documentation covers
the configuration and restoring.

Rastrillo makes a new database file that only the app's user can read and
write, so run the backup as that user, with `User=myapp` in its service.
If the backup must run as another user, give both users access through a
shared group:

1. Set `Group=` to that group in both services. Set
   `StateDirectoryMode=0770` in the app's service.
2. Start the app once to create the database, then stop it.
3. Run `chmod 660 /var/lib/myapp/myapp.db`, then start both services.

An existing database file keeps the mode it has.

## Litestream inside your app

If your host runs one process and cannot run a separate service, your
app can run Litestream itself. It restores the database when it starts
without one, copies each change to your bucket, and tries to copy
the last writes when it stops.

Do not add this to an app on CARLOS, which already copies its database.
Do not run the Litestream service beside it, and give each app its own
place in the bucket. Two copies writing to one place spoil the backup.

Add `cmd/<app>/replicate.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/tmpl"
	"github.com/benbjohnson/litestream"
	_ "github.com/benbjohnson/litestream/s3"
)

// replicate restores the database at path from bucket if its file is
// missing, then copies each change there until stop is called.
func replicate(
	path, bucket string, logger *slog.Logger,
) (stop func() error, err error) {
	// rastrillo generate starts the app too, with nothing to copy.
	// rastrillo dev may run without a bucket.
	if os.Getenv(tmpl.CaptureEnv) != "" ||
		bucket == "" && os.Getenv(tmpl.DevEnv) == "1" {
		return func() error { return nil }, nil
	}
	// Starting anyway would make an empty database on a new machine, and
	// an existing database is never restored.
	if bucket == "" {
		return nil, errors.New("no bucket is set for the database")
	}
	if err := checkFile(path); err != nil {
		return nil, err
	}
	client, err := litestream.NewReplicaClientFromURL(bucket)
	if err != nil {
		return nil, err
	}
	database := litestream.NewDB(path)
	database.SetLogger(logger)
	database.Replica = litestream.NewReplicaWithClient(database, client)
	if err := database.EnsureExists(context.Background()); err != nil {
		return nil, err
	}
	if err := checkNew(database); err != nil {
		return nil, err
	}
	store := litestream.NewStore([]*litestream.DB{database},
		litestream.DefaultCompactionLevels)
	store.Logger = logger
	database.SetLogger(logger) // NewStore replaced it.
	if err := store.Open(context.Background()); err != nil {
		return nil, err
	}
	return func() error { return copyLast(database, store) }, nil
}

// copyLast copies the last writes and stops Litestream. Serve has already
// waited up to 10 seconds for open requests, so this takes 15 at most.
func copyLast(database *litestream.DB, store *litestream.Store) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- errors.Join(database.SyncAndWait(ctx), store.Close(ctx))
	}()
	// Store.Close can outlast ctx when the bucket does not answer.
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("copy the last writes: %w", ctx.Err())
	}
}

// checkFile refuses a path that SQLite and Litestream read as different
// files, an empty file, which Litestream would not restore over, and a
// -wal that a restored database would wrongly take over.
func checkFile(path string) error {
	if path == ":memory:" || strings.HasPrefix(path, "file:") ||
		strings.Contains(path, "?") {
		return fmt.Errorf("%q is not a plain file path", path)
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is a link or a directory, not a file", path)
	}
	if err == nil && info.Size() == 0 {
		return fmt.Errorf("%s is empty, which stops a restore: delete it, "+
			"then start again", path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err = os.Lstat(path + "-wal")
	if err == nil {
		return fmt.Errorf("%s is missing but %s-wal is there: move the "+
			"-wal file somewhere safe, then start again", path, path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// checkNew refuses to start with a new database while the bucket has a
// backup. Litestream reports one it cannot restore as no backup at all.
func checkNew(database *litestream.DB) error {
	_, err := os.Stat(database.Path())
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for level := range litestream.SnapshotLevel + 1 {
		file, err := database.Replica.MaxLTXFileInfo(
			context.Background(), level)
		if err != nil {
			return err
		}
		if file.MaxTXID != 0 {
			return errors.New("the bucket has a backup that cannot be " +
				"restored; use another place in the bucket to start again")
		}
	}
	return nil
}
```

Then add Litestream to the app:

```sh
go get github.com/benbjohnson/litestream/s3@v0.5.21
go mod tidy
```

In `main.go`, call it just before `db.Open`, because a restore needs the
database file to be missing. Change `NOTES` to your app's name in
capitals, as in the `_ORIGIN` line:

```go
	stop, err := replicate(options.DBPath,
		os.Getenv("NOTES_REPLICA_URL"), logger)
	exitOnError(logger, "replicate", err)
```

Then add `stop()` to the line that closes the database. It must come
after `database.Close()`:

```go
	err = errors.Join(err, database.Close(), stop())
```

An app made with v0.69.0 or earlier has no such line. It exits on an
error with the database still open, which skips the last copy. Change its
`main.go` as [App shape](/docs/app-shape) shows before you add this.

Then set it up:

1. Set `<APP>_REPLICA_URL` to an unused place in your bucket, such as
   `s3://my-bucket/notes?region=eu-central-1`. For a bucket that is not
   on AWS, add `&endpoint=https://...&forcePathStyle=true`. Without the
   variable the app does not start, except under `rastrillo dev`.
2. Set `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
3. Keep the database in a directory that only the app's user can open.
   Otherwise other users may be able to read a restored file. The systemd
   service above does this with `StateDirectoryMode=0700`.
4. Give the app at least 30 seconds to stop. It waits up to 10 for open
   requests, then up to 15 for the last copy. Add more if it has slow
   background jobs. Docker gives it 10 unless you pass `--stop-timeout 30`.
5. Test a restore before you rely on it. Start the app on another
   machine with a copy of the bucket and no database, and check that
   your data is there. If the URL points to an empty place in the
   bucket, the app starts with a new, empty database.

The bucket can be behind the database:

- Litestream normally copies changes about once a second. If the bucket
  cannot be reached, it waits longer between tries, up to 5 minutes. Watch
  the log for its errors.
- A crash, or a host that kills the app, skips the last copy.
- A request that is still running after the 10-second wait can write to
  the database after the last copy.

If the disk survives, so do those writes: SQLite keeps them in the
database file and its `-wal` file, so keep both. A power cut can still
lose recent ones, unless you use
[`db.DurableCommits()`](/docs/reference/db#durablecommits).

## A container image

A static Go binary runs on the distroless static image, which includes
CA certificates:

```text
FROM gcr.io/distroless/static
COPY releases/myapp-linux-amd64 /myapp
ENTRYPOINT ["/myapp", "-db", "/data/myapp.db"]
```

Build the binary with `make release RELEASE_GOARCH=amd64` (or `arm64`
for an ARM host) before `docker build`. The image passes no `-addr`, so
the app listens on `$PORT` where the host sets it and on 8080 where it
does not.

Mount a persistent volume at `/data`. Without one, the database is lost
on every deploy.

## Container platforms

Fly, Render, Railway, Miren and similar hosts run the image as one
service. Their limits and plans change, so check the provider's current
documentation. What holds across them:

- **One instance per volume.** SQLite lives on the volume, so the app
  cannot scale out, and a deploy has a short gap while the volume moves
  to the new machine.
- **The port.** On a host that sets `PORT`, there is nothing to do. On
  one that does not, tell it the app listens on 8080.
- **Secrets.** Set the environment variables above as the provider's
  secrets. The provider's proxy counts for
  `<APP>_TRUSTED_PROXY_HOPS`, usually 1.
- **Schedules.** Point the provider's cron or scheduled jobs at the
  scheduled path with the admin-token bearer.
- **Backups.** Some providers snapshot volumes; check how often.
  Litestream to a bucket adds point-in-time recovery.
- **Scale to zero, where offered**, behaves like hibernation:
  background jobs end when the machine stops, so keep them idempotent.
- **Miren.** Run the web service as one fixed instance with a disk at
  `/data`. Its scheduled tasks cannot reach that disk, so a task calls
  the app's scheduled path over HTTP.

## Kubernetes

Run exactly one replica, so two pods never open the same database: a
StatefulSet, or a Deployment with the `Recreate` strategy.

- The image above, listening on 8080, with a `ReadWriteOnce`
  PersistentVolumeClaim at `/data`.
- A Service and an Ingress, with the cluster's TLS.
- Secrets for the environment variables above, including a long random
  `CARLOS_ADMIN_TOKEN`, and `<APP>_TRUSTED_PROXY_HOPS` set to the
  proxies in front of the pod, the Ingress included.
- A CronJob per schedule that calls the scheduled path with that token
  as the bearer.
- Litestream as a sidecar container replicating `/data` to a bucket,
  since a volume snapshot is not point-in-time recovery. Give it the
  same `runAsUser` as the app: no other user can read a new database.

A deploy restarts the one pod, so there is a short gap.

## Moving an app off CARLOS

Bring the database file and point the app at the same bucket. Copy
it from a stopped app, or with SQLite's `.backup`: Rastrillo runs
SQLite in WAL mode, so a plain copy of a running app's file can miss
its latest writes, a revoked token among them. If the
app seals data with its instance key, keep the key: set
`<APP>_INSTANCE_KEY` to the one it had on CARLOS. Before you move
everything, run one copy on the new host to prove the binary and data
work there.
