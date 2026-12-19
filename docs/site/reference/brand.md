# 🤖 brand

`rastrillo brand`

Puts your organisation's logo into your app's icons and link-preview
card, or draws them again after a rename.

```sh
rastrillo brand --logo <file> [--dir <app root>]
rastrillo brand --redraw [--dir <app root>]
```

A new app starts with a favicon, icons and a preview card drawn from its
name, in the colours of its theme. They show that the app is yours, not
that it is your organisation's. `--logo` replaces them with your real
logo. `--redraw` draws them again from the name in `Site.Name`, which you
want after a rename or a change of theme.

Give exactly one of the two. Both or neither prints the usage.

## What it writes

Seven files in the app's `static/` directory:

| File | What it is |
|---|---|
| `favicon.svg` | The mark as a vector. For a PNG or JPEG logo, the picture embedded in an SVG |
| `favicon.ico` | One 32 px PNG |
| `apple-touch-icon.png` | 180 px, with an opaque background |
| `icon-192.png`, `icon-512.png` | The web app icons |
| `og.png` | The 1200 by 630 preview card |
| `site.webmanifest` | The web app manifest, named from `Site.Name` |

It stages every file beside its target first and moves them in together,
and puts the originals back if a move fails, so a refused logo or a
failed write leaves the app as it was. If putting one back fails too,
the error says where that original was kept. It does not touch
`render.go`.

The files are yours from then on. They are not in the set `rastrillo
doctor` compares, because they differ in every app.

## Which logo

An SVG, a PNG or a JPEG. A PNG or JPEG must be at least 512 px on its
short side, so the 512 px icon is never scaled up.

An SVG is refused when it has `<text>` or a filter, which cannot be drawn
the same way everywhere: remove the filter or outline the lettering in
your editor, or pass a PNG or JPEG of at least 512 px on its short side.
It is also refused when it can run a script or load something from
elsewhere: remove the unsafe SVG content, or pass a PNG or JPEG of that
size. In its CSS, `@import`, `image-set()` and `src()` are refused, and
so is a `url()` unless it names a part of the same file or an image
inside it. A backslash in its CSS is refused too, because it can hide
any of these.

The rasteriser skips some SVG elements, such as `clipPath` and `mask`.
When your logo uses one, `brand` names it and tells you to check the
PNGs, which may differ from the SVG.

## Which name and theme

The name is the `Name` of the `ui.Site` in the app's `render.go`. If it
is not there, `brand` looks in the app's other Go files. If it finds no
name, or two that differ, it uses the last element of the module path in
`go.mod`, and says so.

The colours come from the app's `theme.css`. When that file cannot be
read, `brand` uses the theme named in the app's `vendored_test.go`.

## An app without a design system

An app made with `--design-system=false` has no `static/` directory. Its
favicon is a constant in `app.go`. `brand` says so and changes nothing.
An app made by v0.58.0 or earlier has no favicon there. `brand` says how
to get one.
