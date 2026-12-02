package perftest

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"

	"amadan.net/rastrillo/rastrillo/internal/vendored"
)

// stylesheetName is the framework file a page may link a slice of.
const stylesheetName = "core.css"

// pageStylesheet is a stylesheet a page links: the whole it is cut
// from, and the slice the page links in its place, if it does. Both are
// nil for a page that links no copy of it.
type pageStylesheet struct {
	whole, slice []byte
}

func (sheet pageStylesheet) sliced() bool { return sheet.slice != nil }

func (sheet pageStylesheet) unsliced() bool {
	return sheet.whole != nil && sheet.slice == nil
}

// stylesheetOf tells whether the stylesheet called name among a page's
// weights, core.css or a component stylesheet, is a slice by its
// bytes. Assets cuts core.css's slice from core.css, extras.css and
// the page's shell file joined, so the bare file alone is not what a
// slice is short of: a page showing a menu row its slice lacks would
// pass, and the joined files served whole would weigh as a slice.
func stylesheetOf(
	client *http.Client, weights []fileWeight, name string, page []byte,
) (pageStylesheet, error) {
	for _, weight := range weights {
		if weight.name != name {
			continue
		}
		members, err := joinedMembers(client, weight.address, name)
		if err != nil {
			return pageStylesheet{}, err
		}
		for _, whole := range servedWholes(members) {
			if bytes.Equal(whole, weight.body) {
				return pageStylesheet{whole: whole}, nil
			}
		}
		shown := slices.Collect(maps.Keys(shownHooks(page)))
		return pageStylesheet{whole: sourceOf(members, shown),
			slice: weight.body}, nil
	}
	return pageStylesheet{}, nil
}

// joinedFile is a file a stylesheet's URL may carry, as the bare
// static/<name> beside the URL answers it, which Assets does with the
// whole file. body is nil for a file the app does not have.
type joinedFile struct {
	name     string
	joinable bool
	body     []byte
}

// joinedMembers fetches each file vendored.SlicedFrom and JoinableWith
// name for, in their order. The first must answer; the app may have
// deleted any other, as Assets allows.
func joinedMembers(
	client *http.Client, address, name string,
) ([]joinedFile, error) {
	static := "static/" + name
	var members []joinedFile
	for _, member := range slices.Concat(vendored.SlicedFrom(static),
		vendored.JoinableWith(static)) {
		bare, err := url.Parse(address)
		if err != nil {
			return nil, err
		}
		bare.Path = path.Join(path.Dir(bare.Path), path.Base(member))
		bare.RawPath, bare.RawQuery = "", ""
		body, found, err := fetchIfThere(client, bare.String())
		if err == nil && !found && len(members) == 0 {
			err = fmt.Errorf(statusMsg, http.StatusNotFound)
		}
		if err != nil {
			return nil, fmt.Errorf(wholeFailedMsg, address, bare, err)
		}
		members = append(members, joinedFile{path.Base(member),
			!slices.Contains(vendored.SlicedFrom(static), member), body})
	}
	return members, nil
}

// servedWholes are the stylesheets Assets may answer a page's URL with
// whole: the first file alone, as Path links it; the files it is
// sliced from, alone or with one joinable file, as a page whose slice
// cannot be cut links them; and with every joinable file, as a stale
// URL is answered.
func servedWholes(members []joinedFile) [][]byte {
	var sliced, joinable [][]byte
	for _, member := range members {
		switch {
		case member.body == nil:
		case member.joinable:
			joinable = append(joinable, member.body)
		default:
			sliced = append(sliced, member.body)
		}
	}
	wholes := [][]byte{sliced[0], joinedBodies(sliced)}
	for _, file := range joinable {
		wholes = append(wholes, joinedBodies(append(slices.Clone(sliced),
			file)))
	}
	return append(wholes, joinedBodies(slices.Concat(sliced, joinable)))
}

// sourceOf is what a page showing hooks has its slice cut from: the
// files it is sliced from and the one shell file vendored's rule gives
// the page, joined as Assets joins them.
func sourceOf(members []joinedFile, hooks []string) []byte {
	shell, _ := vendored.ShellStylesheet(hooks)
	var files [][]byte
	for _, member := range members {
		if member.body != nil && (!member.joinable || member.name == shell) {
			files = append(files, member.body)
		}
	}
	return joinedBodies(files)
}

// joinedBodies is files as one stylesheet, each starting on a line of
// its own, as Assets joins them.
func joinedBodies(files [][]byte) []byte {
	return bytes.Join(files, []byte("\n"))
}
