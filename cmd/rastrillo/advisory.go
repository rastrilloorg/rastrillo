package main

import "golang.org/x/mod/semver"

// advisories lists, for each security advisory, the releases that ship
// its fix: a backport first, the main line last. An upgrade makes an
// app's review due only across one of them, so add each security
// release here; TestAdvisoriesMatchTheChangelog holds the two together.
var advisories = [][]string{
	{"v0.52.1", "v0.55.0"}, // docs/security-reviews/2026-12.md
	{"v0.59.0"},            // docs/security-reviews/2026-12-v0.59.0.md
	{"v0.66.0"},            // docs/security-reviews/2026-12-v0.66.0.md
	{"v0.70.0"},            // docs/security-reviews/2027-01-v0.70.0.md
}

// advisoryCrossed is the release whose fixes required has and reviewed
// lacks, or "" when the review already covers every advisory.
func advisoryCrossed(reviewed, required string) string {
	crossed := ""
	for _, fixes := range advisories {
		if fixRelease(reviewed, fixes) != "" {
			continue
		}
		if release := fixRelease(required, fixes); release != "" &&
			(crossed == "" || semver.Compare(release, crossed) < 0) {
			crossed = release
		}
	}
	return crossed
}

// fixRelease is the release in fixes that version builds on, or "". A
// backport covers only its own minor; the main line covers what follows.
func fixRelease(version string, fixes []string) string {
	for index, release := range fixes {
		mainLine := index == len(fixes)-1
		sameMinor := semver.MajorMinor(version) == semver.MajorMinor(release)
		if semver.Compare(version, release) >= 0 && (mainLine || sameMinor) {
			return release
		}
	}
	return ""
}
