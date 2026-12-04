package main

// securityReviewsTemplate is .rastrillo/security-reviews.txt: the log
// `rastrillo security` reads. It starts with comments only, so a new
// app has no review recorded.
const securityReviewsTemplate = `# Security reviews of this app, newest last.
# skill/security.md in rastrillo says how to review and when one is due.
#
#   <YYYY-MM-DD> <full|partial> <rastrillo version> <commit> <reviewer> <open findings>
#
# Only a full review restarts the 90-day clock. For example:
#   2026-12-03 full v0.54.0 3f9c2ab alice 0
`
