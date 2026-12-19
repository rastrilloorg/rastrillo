package main

import (
	"fmt"
	"go/ast"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"
)

// headTemplates are site-head and the templates it fills its tags from.
var headTemplates = []string{"site-head", "description", "image", "image-alt",
	"share-title", "share-path"}

// headClash is a template of the app's under one of those names.
type headClash struct{ path, name string }

// headClashes reads every template for them. One that does not parse may
// have any, so it counts with those that could not be read.
func (findings *report) headClashes() []headClash {
	var clashes []headClash
	for _, path := range slices.Sorted(maps.Keys(findings.templates)) {
		src := findings.templates[path]
		trees, err := parseTemplate(src)
		if err != nil {
			findings.unreadable = append(findings.unreadable, path)
			continue
		}
		for _, name := range headTemplates {
			if trees[name] != nil && !sharesTheApp(path, name, trees) {
				clashes = append(clashes, headClash{path, name})
			}
		}
	}
	return clashes
}

// sharesTheApp reports whether a sign-in page's template is the one
// rastrillo new writes there, or doctor says to: it is there for site-head.
func sharesTheApp(
	path, name string, trees map[string]*parse.Tree,
) bool {
	stock, err := parseTemplate(scaffoldFile("signin.html"))
	return err == nil && filepath.Base(path) == "signin.html" &&
		stock[name] != nil &&
		stock[name].Root.String() == trees[name].Root.String()
}

// definesSiteHead reports whether the app has a template of its own by
// the partial's name, which every call in its layouts then means.
func (findings *report) definesSiteHead() bool {
	for _, src := range findings.templates {
		trees, err := parseTemplate(src)
		if err == nil && trees["site-head"] != nil {
			return true
		}
	}
	return false
}

// adviseOnSiteFuncs names the lines that may give the app's templates a
// func called siteHead, and reports whether there are any. A map of page
// data may have one, but an assignment does not say which map it is. The
// funcs may be in a generated file, which -fix never edits but reads.
func (findings *report) adviseOnSiteFuncs(app *appCode) bool {
	found := false
	sources := app.production()
	for _, path := range slices.Sorted(maps.Keys(sources)) {
		file := parseGo(sources[path])
		for _, key := range file.funcKeys() {
			if name, _ := stringOf(key); name == "siteHead" {
				found = true
				findings.adviseAtEdited(path, file.line(key),
					doctorHeadFunc)
			}
		}
	}
	return found
}

// funcKeys are the keys of the file's FuncMap literals and of every map
// element it assigns.
func (file *goFile) funcKeys() []ast.Expr {
	var keys []ast.Expr
	for _, lit := range nodesOf[*ast.CompositeLit](file.tree) {
		funcs, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || funcs.Sel.Name != "FuncMap" {
			continue
		}
		for _, elt := range lit.Elts {
			if pair, ok := elt.(*ast.KeyValueExpr); ok {
				keys = append(keys, pair.Key)
			}
		}
	}
	for _, assign := range nodesOf[*ast.AssignStmt](file.tree) {
		for _, target := range assign.Lhs {
			if index, ok := target.(*ast.IndexExpr); ok {
				keys = append(keys, index.Index)
			}
		}
	}
	return keys
}

// headLinks are the rels of the links site-head writes, and headMetas
// the names and properties of its metas.
var (
	headLinks = []string{"apple-touch-icon", "icon", "manifest"}
	headMetas = []string{"color-scheme", "description", "og:description",
		"og:image", "og:image:alt", "og:image:height", "og:image:width",
		"og:locale", "og:site_name", "og:title", "og:type", "og:url",
		"theme-color", "twitter:card"}
)

// siteHeadTag matches one of those tags. Its first group is a link's rel,
// and empty for a meta.
var siteHeadTag = regexp.MustCompile(`(?i)<(?:link\s(?:[^>]*\s)?` +
	`rel\s*=\s*["']?(?:shortcut )?(` + strings.Join(headLinks, "|") +
	`)|meta\s(?:[^>]*\s)?(?:name|property)\s*=\s*["']?(?:` +
	strings.Join(headMetas, "|") + `))["'\s/>]`)

// adviseOnTags names the lines of a template that write a tag site-head
// writes too. The head block is the app's own place for tags, but an
// icon there is a second one: until site-head, it was where a favicon
// went. A page has no other text in the head.
func (findings *report) adviseOnTags(path string, layout bool) {
	src, _ := findings.editedOrRead(path)
	trees, err := parseTemplate(src)
	if err != nil {
		return
	}
	for _, match := range siteHeadTag.FindAllStringSubmatchIndex(src, -1) {
		line := strings.Count(src[:match[0]], "\n") + 1
		icon := match[2] >= 0 &&
			!strings.EqualFold(src[match[2]:match[3]], "manifest")
		inBlock := trees["head"] != nil &&
			holdsText(trees["head"].Root, match[0])
		inLayout := layout && !inBlock && inText(trees, match[0])
		switch {
		case icon && inBlock && !layout:
			findings.adviseAtEdited(path, line, doctorIconInPage)
		case icon && (inBlock || inLayout):
			findings.adviseAtEdited(path, line, doctorIconTwice)
		case inLayout:
			findings.adviseAtEdited(path, line, doctorTagTwice)
		}
	}
}

// adviseOnPageTags is adviseOnTags for the pages beside the layouts.
func (findings *report) adviseOnPageTags(
	templates string, layouts map[string]string,
) {
	for _, path := range slices.Sorted(maps.Keys(findings.templates)) {
		_, isLayout := layouts[path]
		if !isLayout && within(templates, path) {
			findings.adviseOnTags(path, false)
		}
	}
}

func within(folder, path string) bool {
	return strings.HasPrefix(path, folder+string(filepath.Separator))
}

// inText reports whether the byte at offset is text a template writes,
// rather than part of a comment.
func inText(trees map[string]*parse.Tree, offset int) bool {
	for _, tree := range trees {
		if holdsText(tree.Root, offset) {
			return true
		}
	}
	return false
}

// holdsText reports whether the byte at offset is text under node,
// inside an if, with or range included.
func holdsText(node parse.Node, offset int) bool {
	switch node := node.(type) {
	case *parse.TextNode:
		return int(node.Pos) <= offset &&
			offset < int(node.Pos)+len(node.Text)
	case *parse.ListNode:
		return node != nil && slices.ContainsFunc(node.Nodes,
			func(child parse.Node) bool { return holdsText(child, offset) })
	case *parse.IfNode:
		return holdsText(node.List, offset) ||
			holdsText(node.ElseList, offset)
	case *parse.WithNode:
		return holdsText(node.List, offset) ||
			holdsText(node.ElseList, offset)
	case *parse.RangeNode:
		return holdsText(node.List, offset) ||
			holdsText(node.ElseList, offset)
	}
	return false
}

// adviseOnClashes says why a layout gets no site-head. While no layout
// has one, a template under its names is the app's own and can be
// renamed. Once one has, it may be there to fill it, which only the
// person knows.
func (findings *report) adviseOnClashes(
	clashes []headClash, lacking []string, called bool,
) {
	if !called || len(clashes) == 0 {
		for _, clash := range clashes {
			findings.adviseOn(clash.path,
				fmt.Sprintf(doctorHeadRename, clash.name))
		}
		return
	}
	for _, path := range lacking {
		findings.adviseOn(path, fmt.Sprintf(doctorHeadNames,
			rel(findings.dir, clashes[0].path), clashes[0].name))
	}
}
