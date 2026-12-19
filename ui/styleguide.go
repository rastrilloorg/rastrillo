package ui

// styleguideSamples are the canonical markup samples for the class
// idioms — structural components with arbitrary bodies that a Go
// template partial cannot wrap. Styleguide returns them, and
// ui_test.go's TestIdiomClassesAreStyled keeps them honest against
// Fiesta's stylesheets (the F10 lesson, generalized). ui.go's
// package doc references Styleguide by name rather than duplicating the
// markup, so the two cannot drift.
//
// Icon markup below is the vendored Lucide SVG (icons.go's "kebab",
// "chevron-down" and "help-circle") inlined literally rather than built
// with {{icon "..."}}: these samples are plain HTML strings with no
// template actions, so there is nothing to execute a template func
// against.
var styleguideSamples = map[string]string{
	// button: the set that behaves differently rather than every
	// combination. The size row labels each button with its size, small,
	// default and large side by side, so the difference is the only
	// thing that changes. Variant and size are words in one attribute, so
	// rst-btn="primary sm" composes the way a class list would; a link
	// takes the same look, because a GET is a link even when it looks
	// like an action. The busy state is not here: form-foot's idle and
	// working pair is the one picture of it.
	"button": `<p><button rst-btn type="button">Cancel</button> <button rst-btn="primary" type="button">Save</button> <button rst-btn="ghost" type="button">Preview</button> <button rst-btn="danger" type="button">Delete</button></p>
<p><button rst-btn="primary sm" type="button">Small</button> <button rst-btn="primary" type="button">Default</button> <button rst-btn="primary lg" type="button">Large</button> <a rst-btn href="/orders">View orders</a></p>
<p><button rst-btn="primary block" type="button">Continue</button></p>
<p><button rst-btn type="button" disabled>Archived</button></p>`,
	"box": `<div rst-box-head><h2>Payout</h2><a rst-btn href="/payout/edit">Edit</a></div>
<section rst-box><p>Everything on a screen sits inside boxes.</p><div rst-box-foot>Last updated 2 hours ago</div></section>`,
	"stat-band": `<div rst-stats>
  <div rst-stat="lead"><span rst-stat-label>Revenue this month</span><span rst-stat-num>&euro;48,210</span><span rst-stat-delta rst-tone="positive">+12%</span><span rst-stat-note>vs. last month</span></div>
  <div rst-stat><span rst-stat-label>Orders today</span><span rst-stat-num>318</span></div>
  <div rst-stat><span rst-stat-label>Average basket</span><span rst-stat-num>&euro;41.20</span><span rst-stat-delta rst-tone="negative">&minus;3%</span></div>
  <div rst-stat><span rst-stat-label>Refunds</span><span rst-stat-num>7</span></div>
</div>`,
	"list-grid": `<div rst-card class="orders">
  <div rst-lrow="head"><span>Order</span><span class="rst-m-hide">Status</span><span></span></div>
  <div rst-lrow>
    <a class="rst-nm" href="/orders/AB3PX"><bdi>Grace Hopper</bdi><small>AB3PX · <bdi>grace@example.com</bdi></small></a>
    <span class="rst-m-hide rst-cell-mut">Paid</span>
    <details rst-row-menu name="rst-menus">
      <summary aria-label="Actions for Grace Hopper"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="1"/><circle cx="12" cy="5" r="1"/><circle cx="12" cy="19" r="1"/></svg></summary>
      <div rst-row-menu-panel><a href="/orders/AB3PX">View</a><hr><a class="rst-danger" href="/orders/AB3PX/refund">Refund order…</a></div>
    </details>
  </div>
  <p rst-no-match>No orders match. <a href="/orders">Clear filters</a></p>
</div>
<p rst-count-line>Displaying <strong>1–20</strong> of <strong>412</strong></p>`,
	// dropdown — "rst-menus" is the shared exclusivity group every
	// dropdown, row-menu and locale menu in the library defaults to, so
	// opening any one of them closes whichever was open. The nested
	// rst-menu-group carries a DIFFERENT name on purpose: <details name>
	// exclusivity is document-wide, not sibling-scoped, so a submenu
	// sharing its parent's group would close the parent the instant it
	// opened — the submenu would flash and vanish. The toggle-block
	// stays out of the group because it is not a menu. The topbar's and
	// console's Menu on a phone is one (fiesta.js light-dismisses it
	// with the rest) but stays out too: the account menu opens inside
	// it, and in the same group opening the account menu would close it.
	"dropdown": `<details rst-dropdown name="rst-menus">
  <summary>Filter<span rst-caret aria-hidden="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span><span class="rst-sr-only">Filter orders: Paid</span></summary>
  <div rst-dropdown-menu>
    <a aria-current="true" href="/orders?status=paid">Paid</a>
    <details rst-menu-group name="rst-menus-price" open><summary>Price</summary><div><a href="/orders?price=free">Free</a></div></details>
  </div>
</details>
<span rst-ftok><span rst-ftok-k>Paid</span><a href="/orders" aria-label="Remove filter Paid">✕</a></span>`,
	// form-layout demonstrates the attributes core.css ships for form
	// rhythm and the sticky save bar (rst-form-flow, rst-field-row,
	// rst-grow, rst-form-bar, rst-form-bar-note, rst-form-actions) — no
	// partial emits any of them, since they wrap a caller-composed run
	// of "field" partials rather than a single data shape. The save bar
	// is rst-form-bar and not rst-form-foot: form-foot the partial
	// emits rst-form-foot, the plain closing row, and one attribute
	// cannot carry two rules. Two adjacent [rst-field] divs exercise
	// the rst-form-flow spacing rule; the row's grown field exercises
	// rst-grow. The cancel/save pair reuses the existing buttons (Task
	// 3's ambiguity resolution: no new rst-btn variant needed).
	"form-layout": `<form rst-form-flow method="post" action="/settings">
  <div rst-field>
    <label rst-field-label for="name">Name</label>
    <input rst-input type="text" id="name" name="name">
  </div>
  <div rst-field>
    <label rst-field-label for="email">Email</label>
    <input rst-input type="email" id="email" name="email">
  </div>
  <div rst-field-row>
    <div class="rst-grow" rst-field>
      <label rst-field-label for="city">City</label>
      <input rst-input type="text" id="city" name="city">
    </div>
    <div rst-field>
      <label rst-field-label for="zip">ZIP</label>
      <input rst-input="short" type="text" id="zip" name="zip">
    </div>
  </div>
  <div rst-form-bar>
    <span rst-form-bar-note>Changes save immediately.</span>
    <div rst-form-actions>
      <a rst-btn href="/settings">Cancel</a>
      <button rst-btn="primary" type="submit">Save</button>
    </div>
  </div>
</form>`,
	// tblock reuses field-check's exact switch markup (input + a sibling
	// rst-switch-track) inside its own head, so :has() can key off the
	// same input:checked selector extras.css already ships for the
	// switch. The body is hand-written static HTML — a caller's real
	// body would be a "field" partial render, but this sample has no
	// template engine of its own supplying that, so a plain input
	// stands in for it.
	"tblock": `<div rst-tblock>
  <label rst-tblock-head><input type="checkbox" name="notify" checked>
    <span rst-switch-track aria-hidden="true"></span>
    <span><span rst-tblock-title>Email notifications</span><span rst-tblock-desc>Sent for every reply to a thread you're in.</span></span>
  </label>
  <div rst-tblock-body>
    <div rst-field>
      <label rst-field-label for="notify-freq">Frequency</label>
      <input rst-input type="text" id="notify-freq" name="notify_freq" value="Daily digest">
    </div>
  </div>
</div>`,
	// modal route — the backdrop is marked inert (a real HTML attribute,
	// not a class Fiesta needs to style) so the page behind the
	// panel is unreachable by keyboard or screen reader while the modal
	// is open. The nav rail's current item is aria-current, matching the
	// dropdown and seg-tabs idioms. Closing is the plain rst-modal-close
	// link back to the page the backdrop already shows.
	//
	// The panel is <dialog open> — the rendered-open, non-modal dialog,
	// which is precisely what a modal-as-a-URL is: the server sends the
	// page with the dialog already open and no script ever calls
	// showModal(), so the idiom stays zero-JS while the panel gets the
	// element's dialog role for free — a role that, like every other one,
	// needs a name. aria-labelledby points at the panel's own <h2>, which
	// is already the thing on screen saying what the modal is, so the
	// name is real text in the page's own language rather than a string
	// this library would have to translate. A dialog with no accessible
	// name fails axe's aria-dialog-name and, more to the point, is
	// announced as "dialog" and nothing else.
	//
	// id="modal-title" assumes the one-dialog-per-response pattern this
	// idiom IS — a modal is its own URL, so a response carries one panel.
	// Paste this sample twice on one page and the two ids collide: give
	// each panel its own.
	//
	// Nothing moves to the top layer, so ::backdrop never paints and the
	// [rst-modal-overlay] div remains the scrim. extras.css's
	// dialog[rst-modal-panel] rule undoes the UA dialog block (absolute
	// positioning, auto margins, 1em padding, Canvas colours) so the
	// panel lays out exactly as it did as a div.
	"modal": `<div rst-backdrop inert>
  <div rst-page><h1>Settings</h1></div>
</div>
<div rst-modal-overlay>
  <dialog rst-modal-panel open aria-labelledby="modal-title">
    <nav>
      <a href="/settings/profile" aria-current="page">Profile</a>
      <a href="/settings/billing">Billing</a>
      <a href="/settings/notifications">Notifications</a>
    </nav>
    <section>
      <a rst-modal-close href="/settings" aria-label="Close settings">✕</a>
      <h2 id="modal-title">Profile</h2>
      <p>Update the name and photo shown across the account.</p>
    </section>
  </dialog>
</div>`,
	// help — the CSS tooltip (data-tip, shown via rst-tip::after on
	// hover/focus) is decoration only; aria-label carries the real
	// accessible name so a screen reader user gets the full sentence
	// even though the tooltip itself never reaches the accessibility
	// tree.
	"help": `<a rst-help rst-tip href="/help/orders" target="_blank" rel="noopener" aria-label="Help: orders" data-tip="About orders"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3"/><path d="M12 17h.01"/></svg></a>`,
	// selbox — the label restates the row's own identity ("order
	// AB3PX"), the same disambiguation list-row-action's ActionAria and
	// row-menu's per-row aria-label already use, rather than a bare
	// "checkbox 3 of 12".
	"selbox": `<label rst-selbox><input type="checkbox" aria-label="Select order AB3PX"></label>`,
	// shell-topbar — one of the two page frames a shell puts around
	// [rst-page], as a content page: a skip link first in the DOM, then
	// one bar holding the up link, the title the Menu page shows on a
	// phone, the brand, the nav and the account card, then the page
	// column and a footer. Below 800px the bar is one row: the up link
	// to the Menu page (/menu, with this page's nav link as the
	// fragment), the app's name and the avatar. The nav is not shown
	// there; on the Menu page, whose view is index, it is the page's
	// rows. The account card holds the person, the colour scheme
	// (Appearance), the language and the account's links. Its name is
	// rst-shell-menu, not rst-menus, because the Language row's fallback
	// inside it is in rst-menus and <details name> exclusivity is
	// document-wide. No partial emits the frame — an app's layout
	// template owns its own shell — so this sample is the only exercise
	// these attributes get. The nav's current item is aria-current, the
	// same signal the dropdown and seg-tabs idioms already use.
	"shell-topbar": `<div rst-shell-topbar="page">
  <a rst-skip href="#main">Skip to content</a>
  <header rst-shell-bar><a rst-shell-up href="/menu#nav-home" rel="up" aria-label="Back to Menu"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>Menu</a>
    <h1 rst-shell-title><span><a rst-shell-brand href="/">Notes</a></span><span>Home</span></h1><a rst-shell-brand href="/">Notes</a>
    <nav rst-shell-nav><a id="nav-home" href="/" aria-current="page">Home</a><a id="nav-archive" href="/archive">Archive</a></nav>
    <details rst-dropdown rst-shell-account name="rst-shell-menu"><summary><span rst-shell-avatar><span rst-person-av aria-hidden="true">A</span><span rst-person-name>Ada Lovelace</span></span><span rst-shell-account-label>Account</span><span rst-caret aria-hidden="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span></summary><div rst-dropdown-menu><div rst-shell-who><span rst-person-av aria-hidden="true">A</span><span rst-person-name>Ada Lovelace</span><span rst-person-email>ada@example.com</span></div><div rst-menu-row><span rst-menu-row-label>Appearance</span><div rst-scheme="icons" role="group" aria-label="Appearance"><form method="post" action="/_theme"><input type="hidden" name="scheme" value="light"><input type="hidden" name="return" value="/"><button type="submit" aria-label="Light"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg></button></form><form method="post" action="/_theme"><input type="hidden" name="scheme" value="dark"><input type="hidden" name="return" value="/"><button type="submit" aria-label="Dark" aria-current="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.985 12.486a9 9 0 1 1-9.473-9.472c.405-.022.617.46.402.803a6 6 0 0 0 8.268 8.268c.344-.215.825-.004.803.401"/></svg></button></form><form method="post" action="/_theme"><input type="hidden" name="scheme" value="system"><input type="hidden" name="return" value="/"><button type="submit" aria-label="System"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="20" height="14" x="2" y="3" rx="2"/><line x1="8" x2="16" y1="21" y2="21"/><line x1="12" x2="12" y1="17" y2="21"/></svg></button></form></div></div>
<div rst-menu-row><span rst-menu-row-label>Language</span><button type="button" popovertarget="rst-language"><span lang="en">English</span><span rst-caret aria-hidden="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span></button><details rst-dropdown name="rst-menus"><summary><span lang="en">English</span><span rst-caret aria-hidden="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span></summary></details><div rst-locale popover id="rst-language"><div rst-menu-row><h2>Language</h2><button type="button" popovertarget="rst-language" popovertargetaction="hide">Close</button></div><a href="/en/" lang="en" dir="ltr" aria-current="true">English</a><a href="/ga/" lang="ga" dir="ltr">Gaeilge</a><a href="/zh-Hans/" lang="zh-Hans" dir="ltr">简体中文</a><a href="/es/" lang="es" dir="ltr">Español</a><a href="/hi/" lang="hi" dir="ltr">हिन्दी</a><a href="/pt-PT/" lang="pt-PT" dir="ltr">Português</a><a href="/bn/" lang="bn" dir="ltr">বাংলা</a><a href="/ru/" lang="ru" dir="ltr">Русский</a><a href="/ja/" lang="ja" dir="ltr">日本語</a><a href="/yue/" lang="yue" dir="ltr">廣東話</a><a href="/vi/" lang="vi" dir="ltr">Tiếng Việt</a><a href="/ar/" lang="ar" dir="rtl">العربية</a></div></div><a href="/settings">Settings</a></div></details>
  </header>
  <main rst-page id="main">Content.</main>
  <footer rst-shell-foot>Made with rastrillo</footer>
</div>`,
	// shell-sidebar — the same frame with a rail instead of a bar, as a
	// content page: below 800px the rail is not shown, and the header
	// row is the up link back to the index (the page whose view block
	// says index, where the rail is the whole page), the app's name and
	// the avatar. The bar holds only the up link; the shell places the
	// rail's name and the rail foot's avatar into the same row. The up
	// link's href is the page's up block, the index with this page's nav
	// link as the fragment. The index's heading is the brand, with the
	// page's title as its fallback. The rail's foot is the profile card:
	// the person, the colour scheme, the language and the account's
	// links. No JavaScript: every view is a server-rendered page.
	"shell-sidebar": `<div rst-shell-sidebar="page">
  <a rst-skip href="#main">Skip to content</a>
  <header rst-shell-bar><a rst-shell-up href="/#nav-reports" rel="up" aria-label="Back to Sections"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6"/></svg>Sections</a></header>
  <aside rst-shell-rail><h1 rst-shell-title><span><a rst-shell-brand href="/">Notes</a></span><span>Reports</span></h1><a rst-shell-brand href="/">Notes</a>
    <nav rst-shell-nav><span rst-shell-group>Work</span><a id="nav-dashboard" href="/dashboard">Dashboard</a><a id="nav-reports" href="/reports" aria-current="page">Reports</a></nav>
    <div rst-shell-rail-foot><details rst-dropdown rst-shell-profile name="rst-shell-menu"><summary><span rst-shell-avatar><span rst-person-av aria-hidden="true">A</span><span rst-person-name>Ada Lovelace</span></span></summary><div rst-dropdown-menu><div rst-shell-who><span rst-person-av aria-hidden="true">A</span><span rst-person-name>Ada Lovelace</span><span rst-person-email>ada@example.com</span></div><div rst-menu-row><span rst-menu-row-label>Appearance</span><div rst-scheme="icons" role="group" aria-label="Appearance"><form method="post" action="/_theme"><input type="hidden" name="scheme" value="light"><input type="hidden" name="return" value="/reports"><button type="submit" aria-label="Light"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg></button></form><form method="post" action="/_theme"><input type="hidden" name="scheme" value="dark"><input type="hidden" name="return" value="/reports"><button type="submit" aria-label="Dark" aria-current="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.985 12.486a9 9 0 1 1-9.473-9.472c.405-.022.617.46.402.803a6 6 0 0 0 8.268 8.268c.344-.215.825-.004.803.401"/></svg></button></form><form method="post" action="/_theme"><input type="hidden" name="scheme" value="system"><input type="hidden" name="return" value="/reports"><button type="submit" aria-label="System"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="20" height="14" x="2" y="3" rx="2"/><line x1="8" x2="16" y1="21" y2="21"/><line x1="12" x2="12" y1="17" y2="21"/></svg></button></form></div></div>
<div rst-menu-row><span rst-menu-row-label>Language</span><button type="button" popovertarget="rst-language"><span lang="en">English</span><span rst-caret aria-hidden="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span></button><details rst-dropdown name="rst-menus"><summary><span lang="en">English</span><span rst-caret aria-hidden="true"><svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span></summary></details><div rst-locale popover id="rst-language"><div rst-menu-row><h2>Language</h2><button type="button" popovertarget="rst-language" popovertargetaction="hide">Close</button></div><a href="/en/" lang="en" dir="ltr" aria-current="true">English</a><a href="/ga/" lang="ga" dir="ltr">Gaeilge</a><a href="/zh-Hans/" lang="zh-Hans" dir="ltr">简体中文</a><a href="/es/" lang="es" dir="ltr">Español</a><a href="/hi/" lang="hi" dir="ltr">हिन्दी</a><a href="/pt-PT/" lang="pt-PT" dir="ltr">Português</a><a href="/bn/" lang="bn" dir="ltr">বাংলা</a><a href="/ru/" lang="ru" dir="ltr">Русский</a><a href="/ja/" lang="ja" dir="ltr">日本語</a><a href="/yue/" lang="yue" dir="ltr">廣東話</a><a href="/vi/" lang="vi" dir="ltr">Tiếng Việt</a><a href="/ar/" lang="ar" dir="rtl">العربية</a></div></div><a href="/settings">Settings</a></div></details></div>
  </aside>
  <main rst-shell-main id="main"><div rst-page>Content.</div></main>
</div>`,
}

// StyleguideCSS is the rule the list-grid sample's card takes its
// columns from, as an app writes it in its own stylesheet. The sample
// cannot carry it: the CSP drops a style attribute and a <style> block
// alike.
func StyleguideCSS() string {
	return ".orders { --rst-cols: 2fr 110px var(--rst-col-menu); }"
}

// Styleguide returns the canonical markup for every markup idiom —
// structural components with arbitrary bodies that a template partial
// cannot wrap, such as the section box, the list-grid card and the page
// shells. It is the source ui_test.go's TestStyleguideSamplesRender and
// TestIdiomClassesAreStyled hold honest against Fiesta's stylesheets:
// a sample cannot use a hook they do not style, and every idiom hook
// they ship must appear in some sample.
//
// The returned map is a copy; mutating it does not affect future calls.
func Styleguide() map[string]string {
	out := make(map[string]string, len(styleguideSamples))
	for k, v := range styleguideSamples {
		out[k] = v
	}
	return out
}
