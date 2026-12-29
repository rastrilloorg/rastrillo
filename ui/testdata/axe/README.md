# axe-core, vendored

`axe.min.js` is [axe-core](https://github.com/dequelabs/axe-core), Deque's
accessibility rules engine, vendored so the WCAG gate runs from the checkout
and not from the network.

    version   4.14.1
    file      axe.min.js
    sha256    29348999450cdf2849a8e70b7912fc2da85a849da39c0d0d5394f51d4a9ed95c
    source    https://cdnjs.cloudflare.com/ajax/libs/axe-core/4.14.1/axe.min.js
    verified  byte-identical to https://cdn.jsdelivr.net/npm/axe-core@4.14.1/axe.min.js
    licence   MPL-2.0 (the header comment in the file is the notice)

## This is test data

It is read by `internal/designsystem/a11y_test.go` (build tag `browser`), which
injects it into a headless Chromium and scans the design-system gallery —
served straight out of `designsystem.Render()`, in memory, since the gallery is
generated at the publishing site's build rather than kept in this repository.
The engine is not embedded, not served, not part of `ui.ShimJS()`, and reaches
none of the 369 files the gallery renders. Two untagged tests assert all of
that, so they run on every `go test ./...` and not only when a browser is
around: `TestVendoredAxeIsNotAShippedAsset` in `ui/axe_test.go` holds the
library's assets and the embedded template tree, and
`TestVendoredAxeStaysOutOfTheTree` in `internal/designsystem` holds the render.

## Upgrading

Fetch the new version from both CDNs above, check the two copies are identical,
replace the file, and update the version and sha256 in this README —
`TestVendoredAxeIsThePinnedVersion` reads both out of this file and fails if
either stops describing what is on disk. Then run the scan: a new axe-core
finds things the old one did not, and those findings are the point.

    go test -tags browser -run A11y ./internal/designsystem/
