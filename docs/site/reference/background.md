# 🤖 background

`amadan.net/rastrillo/rastrillo/background`

Work your app starts and nobody waits for: an email sent after the
response, a sweep on a timer, a reminder due in a minute. A `Group`
keeps track of it, so shutting down can stop it before the database
closes.

Work still running when the database closes fails with "sql: database is
closed". In a test, that failure can panic a later, unrelated test.
Start background work through a `Group`, never with a bare `go`
statement or `time.AfterFunc`, and there is always one thing to stop.

## Starting work

```go
type Group struct { /* unexported; the zero value is ready */ }

func (g *Group) Go(fn func()) bool
func (g *Group) After(d time.Duration, fn func()) *Timer
func (g *Group) Loop(ctx context.Context, every time.Duration, pass func())
func (g *Group) Done() <-chan struct{}
```

`Go` runs `fn` on its own goroutine. Once the group has stopped, it runs
nothing and returns `false`. If you keep a flag saying the work is
running, clear it when `Go` returns `false`, or the work looks busy
forever.

`After` runs `fn` once `d` has passed, like `time.AfterFunc`. Once the
group has stopped, it returns `nil`.

```go
type Timer struct { /* unexported */ }

func (t *Timer) Stop() bool
```

`After` returns a `Timer`. To cancel it, call the `Timer`'s own `Stop`,
which also removes it from the group. `Stop` is safe on the `nil` a
stopped group returns.

`Loop` runs `pass` once straight away, then every `every`, until `ctx`
is cancelled or the group stops. A pass that has started always
finishes.

`Done` is closed when the group stops. Use it in work that waits on
something else and must notice the stop.

## Stopping

```go
func (g *Group) Stop()
```

`Stop` refuses new work, cancels timers that have not fired, and waits
for work already running to finish. Call it before you close the
database. It is safe to call more than once.

Set `Options.Background` and `Serve` calls `Stop` for you, after the
last request finishes and before the database closes. The close function
`Handler` returns does the same, so tests shut down in the same order.

```go
func (g *Group) Shutdown(ctx context.Context) error
func (g *Group) Running() []string
```

`Shutdown` stops the group the same way, but waits only until `ctx`
ends. It returns `nil` if all the work finished, or `ctx.Err()` if some
is still running. Only the wait has a deadline: work still running
carries on until it returns or the process exits, because nothing can
stop a goroutine.

Use it when something else is waiting on your process to exit, such as
a deploy restarting it. Give it what is left of your shutdown budget,
and exit when it returns. `Serve` still calls `Stop`, so this is for a
group you stop yourself.

`Running` names the work running right now: the function you gave `Go`
or `After`, or the pass of a `Loop` that is mid-pass. A function or
closure comes with the file and line it starts at, and a method value
with its name alone. When `Shutdown` returns an error, log `Running` so
you can see what held it up. It is a snapshot, and the names are a
guide for a person: work can finish before you log them, and two
closures made from the same code share a name.

```go
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
if err := group.Shutdown(ctx); err != nil {
	log.Printf("exiting with background work running: %v",
		group.Running())
}
```

## Untracked

```go
func Untracked(dir string, allow ...string) ([]string, error)
```

`Untracked` lists every `go` statement and `time.AfterFunc` call in a
directory's Go files, skipping tests and any files you name in `allow`.
Fail a test on anything it returns, and nobody can start work the group
cannot stop.

```go
func TestBackgroundWorkIsTracked(t *testing.T) {
	offences, err := background.Untracked(".", "serve.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range offences {
		t.Error(o)
	}
}
```

The goroutine that runs your HTTP server is the usual file to allow. It
ends when the server shuts down, not when the group stops.

It reads the code as written, so a renamed `time` import, or a goroutine
started inside another package, gets past it.

Work that must survive a restart does not belong in a group. Use the
[outbox](/docs/outbox), which keeps it in the database.
