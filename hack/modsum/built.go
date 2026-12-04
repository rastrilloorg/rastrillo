package main

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
)

// download is what go mod download -json says of one module version.
type download struct{ Dir, GoMod, Sum, Error string }

// checkCache refuses unless the module cache holds the tag's source:
// the zip's recorded hash, the extracted directory the compiler read,
// which the go command does not hash again once extracted, and the
// go.mod it chose dependencies from, which it fetches apart from the
// zip.
func checkCache(tag module.Version, sum string, goMod []byte) error {
	cached, err := downloaded(tag)
	if err != nil {
		return err
	}
	if cached.Sum != sum {
		return fmt.Errorf("the module proxy's %s@%s is %s; the tag's "+
			"source is %s", tag.Path, tag.Version, cached.Sum, sum)
	}
	dirSum, err := dirhash.HashDir(cached.Dir, tag.String(), dirhash.Hash1)
	if err != nil {
		return err
	}
	if dirSum != sum {
		return fmt.Errorf("the module cache's source in %s is %s, not "+
			"the tag's %s", cached.Dir, dirSum, sum)
	}
	resolved, err := os.ReadFile(cached.GoMod)
	if err != nil {
		return err
	}
	if !bytes.Equal(resolved, goMod) {
		return fmt.Errorf("the go.mod the go command resolved %s from, "+
			"%s, is not the tag's", tag, cached.GoMod)
	}
	return nil
}

// downloaded runs go mod download outside any module, since the
// release checkout is the very module and the go command refuses a
// version of the main module.
func downloaded(tag module.Version) (download, error) {
	var result download
	scratch, err := os.MkdirTemp("", "modsum-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(scratch)
	command := exec.Command("go", "mod", "download", "-json", tag.String())
	command.Dir = scratch
	command.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	out, err := command.Output()
	if jsonErr := json.Unmarshal(out, &result); jsonErr != nil {
		return result, fmt.Errorf("go mod download %s: %v %v", tag, err,
			jsonErr)
	}
	if result.Error != "" || err != nil {
		return result, fmt.Errorf("go mod download %s: %v %s", tag, err,
			result.Error)
	}
	return result, nil
}

// checkBinary refuses a binary whose build info names another module,
// version or source hash than the tag's, or a dependency the tag's
// go.sum does not list.
func checkBinary(binary string, tag module.Version, sum string,
	listed map[string]bool) error {
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		return err
	}
	built := info.Main
	if built.Path != tag.Path || built.Version != tag.Version ||
		built.Sum != sum {
		return fmt.Errorf("%s was built from %s %s %s, not the tag's %s",
			binary, built.Path, built.Version, built.Sum, sum)
	}
	for _, dependency := range info.Deps {
		line := dependency.Path + " " + dependency.Version + " " +
			dependency.Sum
		if dependency.Replace != nil || !listed[line] {
			return fmt.Errorf("%s links %s %s, which the tag's go.sum "+
				"does not list", binary, dependency.Path,
				dependency.Version)
		}
	}
	return nil
}
