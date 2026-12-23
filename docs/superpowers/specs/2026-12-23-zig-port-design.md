# Rastrillo in Zig

Paul asked about Zig on 2026-12-23, after it did well in the bakeoff. This
is the short design, resting on `2026-12-23-conformance-design.md` and the
designs of the other ports. It is all Claude's call, for Paul to change.

## Intent

The smallest and lightest Rastrillo that a person could still run in
earnest: one static file of a few MB, a few MB of memory at rest, and as
fast as SQLite allows. Next to the plain `zig` entry in the bakeoff it
shows what Rastrillo costs and saves.

## The interface

- A handler is a function that takes what it needs and returns a page or
  an error. Zig's errors do the work that exceptions do elsewhere:
  `try mine.find(Note, id)` ends the handler with a 404 when the note is
  someone else's.
- Memory is the library's business. Each request has an arena, freed when
  the answer is sent, so a handler never frees anything.
- What can be checked while compiling is checked then: a form is a
  struct, a row is a struct, a route's handler must have the right shape,
  a static file that does not exist does not compile, and a query has as
  many values as it has places. The compile error says what to type.
- HTML escapes by default, and the unsafe form has a long name.
- It reads like Zig: no macros imitated, no hidden allocation outside the
  request, no hidden control flow. Where readable and idiomatic differ,
  idiomatic Zig wins, since a Zig developer reads it.

A handler should come out about like this:

```zig
fn createNote(r: *Request, mine: Mine) !Response {
    const form = try r.form(struct { title: []const u8, body: []const u8 = "" });
    form.require(.title, "Give the note a title.");
    if (form.wrong()) return notesPage(r, try mine.all(Note), form);

    try mine.add(Note, .{ .title = form.value.title, .body = form.value.body });
    return r.redirect("/notes", .{ .notice = "Note created." });
}
```

## Known limits

A panic, such as an index out of range, ends a Zig process unless the app
replaces the panic handler, and what can be done safely in one is an open
question for the port. If the answer is "nothing", the crash rules (HTTP-3
on a crash, ERR-1 to ERR-4) are known failures, as in Blood. Zig is 0.x,
and each release may break the port.

## What is used

Zig 0.17.0, its standard library's HTTP server, and SQLite's own source
compiled in. Repo `rastrillo/zig`, private. Bakeoff entry `zig-rastrillo`,
built like the others, once the port passes what it can.
