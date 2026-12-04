package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	modzip "golang.org/x/mod/zip"
)

// sourceSum zips the module at commit by the go command's file rules
// and hashes the zip as go.sum does.
func sourceSum(repo, commit string, version module.Version) (string, error) {
	files, err := archive(repo, commit)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp("", "modsum-*.zip")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	err = modzip.Create(file, version, files)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	return dirhash.HashZip(file.Name(), dirhash.Hash1)
}

// archive lists the files git archive gives for commit as the go
// command runs it: in a bare repository whose info/attributes turns off
// export-ignore and export-subst, so a .gitattributes in the tree or in
// the checkout cannot change the hash. The bare repository borrows the
// checkout's objects, so the checkout itself is left untouched;
// modzip.CreateFromVCS would honour the attributes, and refuses a
// worktree, which releases are made from.
func archive(repo, commit string) ([]modzip.File, error) {
	common, err := git(repo, "rev-parse", "--path-format=absolute",
		"--git-common-dir")
	if err != nil {
		return nil, err
	}
	bare, err := os.MkdirTemp("", "modsum-*.git")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(bare)
	if _, err := git(bare, "init", "-q", "--bare", bare); err != nil {
		return nil, err
	}
	objects := strings.TrimSpace(string(common)) + "/objects\n"
	err = os.WriteFile(filepath.Join(bare, "objects", "info", "alternates"),
		[]byte(objects), 0o644)
	if err == nil {
		err = os.WriteFile(filepath.Join(bare, "info", "attributes"),
			[]byte("* -export-subst -export-ignore\n"), 0o644)
	}
	if err != nil {
		return nil, err
	}
	out, err := git(bare, "--git-dir="+bare, "-c", "core.autocrlf=input",
		"-c", "core.eol=lf", "archive", "--format=zip", "--end-of-options",
		commit)
	if err != nil {
		return nil, err
	}
	return zipFiles(out)
}

func zipFiles(archived []byte) ([]modzip.File, error) {
	reader, err := zip.NewReader(bytes.NewReader(archived),
		int64(len(archived)))
	if err != nil {
		return nil, err
	}
	var files []modzip.File
	for _, entry := range reader.File {
		if !strings.HasSuffix(entry.Name, "/") {
			files = append(files, zipEntry{entry})
		}
	}
	return files, nil
}

type zipEntry struct{ entry *zip.File }

func (file zipEntry) Path() string { return file.entry.Name }

func (file zipEntry) Lstat() (os.FileInfo, error) {
	return file.entry.FileInfo(), nil
}

func (file zipEntry) Open() (io.ReadCloser, error) { return file.entry.Open() }

func gitShow(repo, commit, name string) ([]byte, error) {
	return git(repo, "show", "--end-of-options", commit+":"+name)
}

func git(dir string, args ...string) ([]byte, error) {
	var out, errOut bytes.Buffer
	command := exec.Command("git", args...)
	command.Dir, command.Stdout, command.Stderr = dir, &out, &errOut
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "),
			err, &errOut)
	}
	return out.Bytes(), nil
}
