package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// previewTag matches a meta tag that a link preview is made from. Its
// first group is the tag's name or property.
var previewTag = regexp.MustCompile(`(?i)<meta\s(?:[^>]*\s)?` +
	`(?:name|property)\s*=\s*["']?` +
	`((?:og|twitter):[\w:.-]+|description)["'\s/>]`)

// previewBlocks are the blocks site-head writes such tags from, by tag.
// It writes the other tags in headMetas without one.
var previewBlocks = map[string]string{
	"description":         "description",
	"og:description":      "description",
	"twitter:description": "description",
	"og:image":            "image",
	"og:image:url":        "image",
	"og:image:secure_url": "image",
	"twitter:image":       "image",
	"twitter:image:src":   "image",
	"og:image:alt":        "image-alt",
	"twitter:image:alt":   "image-alt",
	"og:title":            "share-title",
	"twitter:title":       "share-title",
	"og:url":              "share-path",
}

// ownHead finds the start of a page's head, whole or not.
var ownHead = regexp.MustCompile(`(?i)<head[\s>]`)

// adviseOnPreviews names the preview tags the app already writes in a
// layout that lacks site-head, or in a template beside the layouts that
// fills one, and reports whether there are any. site-head goes near the
// top of the head, and the first image or title there is the one a chat
// app takes, so it would displace them.
func (findings *report) adviseOnPreviews(
	templates string, lacking []string,
) bool {
	found := false
	for _, path := range slices.Sorted(maps.Keys(findings.templates)) {
		src, _ := findings.editedOrRead(path)
		// A page with a head of its own, as an email has, is not drawn
		// inside a layout.
		fills := within(templates, path) && !ownHead.MatchString(src)
		if fills || slices.Contains(lacking, path) {
			found = findings.adviseOnPreviewTags(path, src) || found
		}
	}
	if found {
		for _, path := range lacking {
			findings.adviseOn(path, doctorHeadPreview)
		}
	}
	return found
}

func (findings *report) adviseOnPreviewTags(path, src string) bool {
	trees, err := parseTemplate(src)
	if err != nil {
		return false
	}
	found := false
	for _, match := range previewTag.FindAllStringSubmatchIndex(src, -1) {
		if inText(trees, match[0]) {
			found = true
			line := strings.Count(src[:match[0]], "\n") + 1
			findings.adviseAtEdited(path, line,
				previewAdvice(strings.ToLower(src[match[2]:match[3]])))
		}
	}
	return found
}

func previewAdvice(tag string) string {
	if block := previewBlocks[tag]; block != "" {
		return fmt.Sprintf(doctorPreviewBlock, block)
	}
	if tag == "og:type" {
		return doctorPreviewType
	}
	if slices.Contains(headMetas, tag) {
		return doctorPreviewOwn
	}
	return doctorPreviewKeep
}
