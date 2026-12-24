# Give the app a look of its own

**The shipped theme is where an app starts, never what it ships.** It is
neutral on purpose, so an app that keeps it looks like every other one.
Fiesta finishes the parts that should be the same everywhere: controls,
states, spacing, phones, accessibility. The colour, the type, the shape
and one idea nobody else would have are the app's, and they are your
work.

## Offer a design session

In a new app, once you know what it is for and before you style a page,
offer the person a short design session. Say what it is in one line: a
few questions, two or three directions to look at, and a look that is
theirs. Offer once. If they say no, or don't take it up, follow "When
there is no session" below. Don't hold up other work for the answer.

Don't offer when the app already has a look: a `DESIGN.md`, a theme or
CSS of its own, or a design the person gave you. Follow that. For a
throwaway prototype, don't offer; choose an accent and carry on. An app
made with `--design-system=false` has none of the files named below.

1. **Ask, all at once.** Who uses it, and where: at a desk, outdoors on
   a phone? Which three words should it feel like? What do they like the
   look of, and what do they dislike: an app, a shop, a poster, a book?
   What is fixed already: a logo, colours, a typeface?
2. **Show two or three directions.** Draw the same real screen of this
   app in each, with content it would really hold. Make them differ in
   type, shape, density and idea, not one layout in three colours. Name
   each and say in one line why it suits. The person must see them, as
   pages or screenshots, in light and dark: never ask them to choose
   from a description.
3. **Settle one.** Expect "the type from the first and the colour from
   the third". Fix the colour, type, shape and density, and the one
   distinctive idea.
4. **Write `DESIGN.md`** at the app's root: who it is for, the three
   words, each decision and its value, the idea and where it appears,
   and what to avoid. Read it before every new screen. Delete the
   directions not chosen.

## The one idea

Take it from the app's subject, so that it would look wrong in any other
app: a booking drawn as a ticket with a torn edge, a library whose rows
have coloured spines, a rota laid out like the paper one on the wall.
Use it where it helps somebody recognise or read something, in one or
two places, and keep the rest quiet. A gradient, a glow, emoji for icons
or a card round everything is not an idea: any app could have it.

## Put it in the app

- **Colour:** edit `--rst-accent` and `--rst-bg` where they stand, in
  the first `:root` of `static/theme.css`, each as `light-dark(#hex,
  #hex)`: the icons and the browser's bar are read from that rule, and
  a second `:root` changes the page but not them. Set
  `--rst-accent-strong` and `--rst-accent-soft` to match. `day` works
  out its fills and tints from the accent; for Firefox before 128, which
  can't, change its fallbacks too (`--rst-accent-fill` and the three
  that follow it). Name `theme.css` in `vendoredIsMine`
  (`vendored_test.go`; a `bare` app has none). Then draw the icons again:
  `rastrillo brand --redraw`, or `--logo <file>` for an app with a logo.
- **Everything else** goes in a stylesheet of the app's, say
  `static/app.css`, linked after `theme.css` and just before `{{block
  "head" .}}` in `templates/layout.html`, and in `templates/stage.html`
  if there is one: the sign-in page uses that. Override tokens on `:root`:
  `--rst-font`, `--rst-radius`, `--rst-title-size`, `--rst-title-weight`,
  `--rst-surface`, `--rst-line`.
- **Type:** a system stack costs nothing. A webfont is a `woff2` in
  `static/`, with a licence that allows it and `font-display: swap`;
  the CSP refuses one from another site.
- **The idea** is markup and CSS of the app's own, under its own prefix,
  never `rst-`.
- **Sign-in** is the first page everyone sees: `skill/signin.md`.

Leave alone the controls' structure, focus order and focus ring, target
sizes, the phone's navigation, and what the tone colours mean. Never
edit `core.css` or `extras.css` for a look: you would carry the edit
through every upgrade.

Before you call it done, look at the main screens at 390px and on a
desktop, in light, dark and forced colours, and with reduced motion.
At 390px, with real content in, read where every line breaks:

- No number parted from its noun. No stylesheet can fix this one: join
  the pair with a no-break space (`{{.N}}&nbsp;people`; `\u00a0` in Go),
  and join nothing longer.
- No word alone on a last line. Headings take `text-wrap-style: balance`
  and prose `pretty`; do the same for the app's own text elements.
- No hole at the end of a grid, and no border that stops short: an odd
  last cell of two columns spans both (`grid-column: 1 / -1`).

Text needs 4.5:1 against what is behind it, and a control's border 3:1.

## When there is no session

The person said no, or nobody can answer. Choose anyway, from the app's
subject: an accent that isn't the theme's, a type and shape that suit
it, and one idea. Write a short `DESIGN.md`. When you hand over, say in
a line or two what you chose and why. If nobody has been offered the
session yet, offer it there. If they said no, leave it at that.
