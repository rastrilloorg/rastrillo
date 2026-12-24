# Rastrillo in Ruby and in JavaScript

Paul asked for both on 2026-12-23, "with idiomatic, delightfully
human-readable interfaces". This is the short design. It rests on
`2026-12-23-conformance-design.md` and follows
`2026-12-23-rust-and-blood-ports-design.md`. The words in quotes are
Paul's; everything else is Claude's call, for Paul to change.

## Intent

The interface is the product here. Someone who reads a handler aloud
should hear what the app does, and nobody should need to know Rastrillo
to follow an app built with it. The rules in `core` are met underneath,
and an app author does not see them until something goes wrong.

## What makes an interface pass

- A handler reads top to bottom as a sentence: read the form, stop if it
  is wrong, save, redirect with a message.
- The words are the ones people say: `signed_in`, `mine`, `notice`,
  `show`, `redirect`. No `ctx`, no `middleware`, no `repository`.
- One good way to do each thing. No option that only repeats a default.
- Files are found where people put them: `migrations/`, `static/`,
  `views/`. Nothing is configured that can be found.
- The safe thing is the short thing. SQL values are always parameters,
  HTML always escapes, and the unsafe form has a long name.
- An error message says what is wrong and what to type instead.
- No cleverness that hides where a name comes from: an editor can jump
  to every method, and there is no `method_missing` and no `Proxy`.

## Ruby

Ruby 4, Rack 3 on Puma, the `sqlite3` gem, ERB that escapes by default
(Erubi). Repo `rastrillo/ruby`.

```ruby
require "rastrillo"

class Notebook < Rastrillo::App
  origin ENV.fetch("NOTEBOOK_ORIGIN")

  get "/" do
    show :home
  end

  signed_in do
    get "/notes" do
      show :notes, notes: mine.all(:notes)
    end

    post "/notes" do
      title = form.text :title, required: "Give the note a title."
      return show :notes, notes: mine.all(:notes) if form.wrong?

      mine.add :notes, title: title
      redirect "/notes", notice: "Note created."
    end

    post "/notes/:id/delete" do
      mine.delete :notes, id
      redirect "/notes", notice: "Note deleted."
    end
  end

  signed_in within: 15.minutes do
    get("/account") { show :account }
  end
end

Notebook.start
```

A handler becomes a method, so `return` and private helpers work as
usual. A form with errors is shown again with 422, with what the person
typed. `mine` only ever sees the viewer's own rows, and a note that is
someone else's is a 404. Plain SQL is always there:
`db.all "SELECT * FROM notes WHERE title LIKE ?", pattern`.

`15.minutes` would mean changing Ruby's own numbers for every app, so
the port offers it without that, or spells it `minutes: 15`.

## JavaScript

Node 24, ES modules, no dependencies: `node:http` and `node:sqlite`.
Types come with it, so an editor completes every name. No build step.
Repo `rastrillo/js`.

```js
import { rastrillo, html } from "rastrillo";

const notebook = rastrillo({
  origin: process.env.NOTEBOOK_ORIGIN,
  root: import.meta.dirname,
});

notebook.get("/", () => page("Notebook", html`<h1>Notebook</h1>`));

const members = notebook.signedIn();

members.get("/notes", ({ mine }) => notesPage(mine.all("notes")));

members.post("/notes", ({ mine, form, redirect }) => {
  const title = form.text("title", { required: "Give the note a title." });
  if (form.wrong) return notesPage(mine.all("notes"), form);

  mine.add("notes", { title });
  return redirect("/notes", { notice: "Note created." });
});

const notesPage = (notes, form) => page("Notes", html`
  <ul>${notes.map((note) => html`<li>${note.title}</li>`)}</ul>
`);

await notebook.start();
```

SQL is a tagged template, so a value cannot end up in the text:
``db.all`SELECT * FROM notes WHERE title LIKE ${pattern}` ``. A
transaction is an ordinary function that finishes before anything else
runs, since `node:sqlite` is synchronous. That also means a slow query
holds up every request, and the README says so.

## What stays the same

Each port is written from the spec and not from Go, Rust or Blood
source. Each has its `core` probe, a `conform.toml`, vectors, tests and a
README that is enough to build an app from. Astra reviews both. The
repos are private until Paul says otherwise.

The sketches above set the tone, not the last word: the builder may
improve on a name and says why.

## One extra test

A fresh agent that knows nothing of Rastrillo builds a small app from
each README alone. Every place where it stopped, guessed or went
looking in the source is a fault in the interface or the README, and is
fixed there.

## Deploying

Paul asked on 2026-12-23 whether these can be compiled, or are deployed
as a root filesystem. Carloku takes both kinds, and an app keeps the kind
of its first release.

| | One file (`binary`) | Root filesystem (`rootfs`) |
|---|---|---|
| Runs on | Any Carloku box | Only boxes that the account owns |
| JavaScript | Node's single executable: Node and the app in one file, about 120 MB. Needs `carlos ship --jit` | An image with Node. Also needs `--jit` |
| Ruby | Tebako: Ruby, gems and app in one file. Unproven here, and needs a trial | An image with Ruby, as in Carloku's Rails guide |

Neither single file is compiled. It is the language's runtime with the
app packed in. Spinel does compile Ruby, but only part of the language,
and Puma and the `sqlite3` gem are outside it.

The port therefore never assumes that its files lie in a writable
directory, or that `migrations/`, `static/` and `views/` are ordinary
files on disk. Each README shows both ways once each has been tried on a
real box. That is the step after `core` passes.

## Not included

Bakeoff entries. They need the single files above, and the bakeoff has no
plain Ruby or JavaScript app to compare with.
