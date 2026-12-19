// Command modsum checks that release binaries were built from a signed
// tag's own source. hack/release.sh runs it on every binary before the
// release key signs anything, because go install compiles what the
// module proxy and cache hold for the version, and they keep whatever
// they first saw under it (a tag pushed, fetched and then moved).
//
//	go run ./hack/modsum REPO COMMIT VERSION BINARY...
//
// It refuses unless the go.sum hash of the commit's source, zipped by
// the go command's rules, is the hash the module cache recorded and the
// hash of the source directory the compiler read; the cache's go.mod
// is the commit's; and each binary names that module and version, that
// hash, and only dependencies the commit's go.sum lists.
package main

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

func main() {
	if len(os.Args) < 5 {
		fmt.Fprintln(os.Stderr,
			"usage: modsum REPO COMMIT VERSION BINARY...")
		os.Exit(2)
	}
	repo, commit, version := os.Args[1], os.Args[2], os.Args[3]
	if err := vouch(repo, commit, version, os.Args[4:]); err != nil {
		fmt.Fprintln(os.Stderr, "modsum:", err)
		os.Exit(1)
	}
}

func vouch(repo, commit, version string, binaries []string) error {
	goMod, err := gitShow(repo, commit, "go.mod")
	if err != nil {
		return err
	}
	goSum, err := gitShow(repo, commit, "go.sum")
	if err != nil {
		return err
	}
	tag := module.Version{Path: modfile.ModulePath(goMod), Version: version}
	if tag.Path == "" {
		return fmt.Errorf("%s:go.mod names no module", commit)
	}
	sum, err := sourceSum(repo, commit, tag)
	if err != nil {
		return err
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(string(goSum), "\n") {
		listed[strings.Join(strings.Fields(line), " ")] = true
	}
	for _, binary := range binaries {
		if err := checkBinary(binary, tag, sum, listed); err != nil {
			return err
		}
	}
	if err := checkCache(tag, sum, goMod); err != nil {
		return err
	}
	fmt.Println(tag.Path, tag.Version, sum)
	return nil
}
