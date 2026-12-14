# The vendored noble bundle. RECORD.md says what it is; build.mjs makes
# it again from pinned inputs and says how.
#
#   make bundle         rebuild, and compare with the checked-in file,
#                       byte for byte
#   make wycheproof     run the checked-in file against the Wycheproof
#                       files that golden-v2.json pins
#   make bundle-write   rebuild, and write the file: after raising a
#                       pin or changing entry.mjs
#
# Hub CI runs the first two on every push, through the root Makefile's
# noble-bundle-check. Both need the network for what they have not
# kept yet, in NOBLE_BUNDLE_CACHE.
.PHONY: bundle wycheproof bundle-write

bundle:
	node build.mjs check

wycheproof:
	node wycheproof.mjs

bundle-write:
	node build.mjs write
