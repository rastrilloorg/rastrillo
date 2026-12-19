// Package basepathtest checks that an app's pages work under a base
// path.
package basepathtest

import (
	"regexp"
	"slices"
	"strings"
)

var attrRe = regexp.MustCompile(`(?i)\b(href|src|action|formaction|poster|data-[a-z0-9-]+)\s*=\s*("([^"]*)"|'([^']*)')`)

// metaRe is a whole meta tag: a quoted > does not end it.
var metaRe = regexp.MustCompile(
	`(?i)<meta[\s/](?:[^>"']|"[^"]*"|'[^']*')*>`)

// metaAttrRe is one attribute with a value, its name whole: data-content
// is not content. Its groups are attrRe's, then an unquoted value.
var metaAttrRe = regexp.MustCompile(
	`([^\s"'<>/=]+)\s*=\s*("([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// Leaks returns every URL attribute in body whose value is a
// root-absolute path outside base, such as href="/static/t.css" when
// base is /acme, the content of an og:url or og:image meta included.
// Each is returned as it appears in the source, name and quotes
// included, in source order. With base "", it returns nil.
//
// Run it over every page an app renders under a base path in its own
// tests: a leaked path works at the root and 404s under /<slug>, so
// nothing else catches it until someone clicks.
func Leaks(body []byte, base string) []string {
	if base == "" {
		return nil
	}
	var leaks []string
	for _, m := range urlAttributes(body) {
		v := value(body, m)
		if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") {
			continue
		}
		if v == base || strings.HasPrefix(v, base+"/") || strings.HasPrefix(v, base+"?") || strings.HasPrefix(v, base+"#") {
			continue
		}
		leaks = append(leaks, string(body[m[2]:m[1]]))
	}
	return leaks
}

// urlAttributes is where each attribute holding a URL is in body, as
// attrRe's submatch indexes, in source order.
func urlAttributes(body []byte) [][]int {
	found := attrRe.FindAllSubmatchIndex(body, -1)
	for _, tag := range metaRe.FindAllIndex(body, -1) {
		if content := previewAddress(body, tag[0], tag[1]); content != nil {
			found = append(found, content)
		}
	}
	slices.SortFunc(found, func(left, right []int) int {
		return left[0] - right[0]
	})
	return found
}

// previewAddress is the content attribute of the meta tag at
// body[start:end] if it is an og:url or og:image, whose content is a
// URL, and nil for any other meta, whose content is text that may start
// with a slash.
func previewAddress(body []byte, start, end int) []int {
	var content []int
	preview := false
	attributes := metaAttrRe.FindAllSubmatchIndex(body[start:end], -1)
	for _, attribute := range attributes {
		for group, at := range attribute {
			if at >= 0 {
				attribute[group] = at + start
			}
		}
		name := string(body[attribute[2]:attribute[3]])
		switch written := value(body, attribute); strings.ToLower(name) {
		case "property":
			preview = written == "og:url" || written == "og:image"
		case "content":
			content = attribute
		}
	}
	if !preview {
		return nil
	}
	return content
}

// value is the value of a match: group 3 for double quotes, group 4 for
// single, group 5, which only metaAttrRe has, for none.
func value(body []byte, m []int) string {
	for group := 6; group < len(m); group += 2 {
		if m[group] >= 0 {
			return string(body[m[group]:m[group+1]])
		}
	}
	return ""
}
