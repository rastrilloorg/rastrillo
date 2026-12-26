// Package skillreference holds skill/reference.md to the code. Agents read
// that page in place of the source, so a line that has drifted is worse
// than one that is missing. It is all tests, apart from the root package's
// own because they build an app on the packages the page names.
//
// The page has a byte budget of its own, 14,000, in the root's
// skillmd_test.go. An agent carries it through every later request, so it
// stays far below what it replaces: on 2026-12-26 three builds of one
// small app each read 90 to 100 kB of framework source for these facts.
// Splitting it would send them back there for the half they did not open.
package skillreference
