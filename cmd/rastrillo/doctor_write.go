package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// refresh writes files, the icons and doctor's removals and edits as one
// change: a write that fails part way must leave the app as it was,
// never the new calendar.js beside the old datetime.js, or tokens.css
// removed before core.css is there.
func (findings *report) refresh(output io.Writer, files []vendoredFile) error {
	// --force copies a theme.css that diagnose took to be staying.
	if err := findings.drawIcons(files); err != nil {
		return err
	}
	files = slices.Concat(files, findings.icons, findings.upgradeChanges())
	err := findings.replaceTogether(files)
	if err == nil {
		for _, file := range files {
			findings.printWritten(output, file)
		}
	}
	for _, path := range findings.leftBehind {
		fmt.Fprintln(output, path)
	}
	return err
}

// fileOps are the report's moves and removals, which a test can make
// fail, and the lines naming each file a removal that failed left.
type fileOps struct {
	rename     func(from, to string) error
	remove     func(path string) error
	leftBehind []string
}

// doctorLeftBehind is -fix's line for a backup or staged file it could
// not delete. It is user-facing copy, so a change goes through the
// copy review.
const doctorLeftBehind = "  left behind %s (%v): delete it by hand"

// discard deletes a backup or staged file, and notes one it could not.
// For a retired file, deleting its backup is the removal itself.
func (findings *report) discard(path string) {
	remove := os.Remove
	if findings.remove != nil {
		remove = findings.remove
	}
	if path == "" {
		return
	}
	if err := remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		findings.leftBehind = append(findings.leftBehind, fmt.Sprintf(
			doctorLeftBehind, rel(findings.dir, path), err))
	}
}

// replaceTogether stages every new file beside its target before it
// moves any of them in, since a full disk or a read-only file is far
// likelier while writing bytes than while renaming. If a move still
// fails, the moves already made are put back. A file to remove is
// moved to its backup, and back again on a failure.
func (findings *report) replaceTogether(group []vendoredFile) error {
	var staged []string
	defer func() {
		for _, path := range staged {
			findings.discard(path)
		}
	}()
	for _, file := range group {
		path, err := stage(file)
		staged = append(staged, path)
		if err != nil {
			return groupError(group, err)
		}
	}
	var swaps []swap
	for index, file := range group {
		done, err := findings.swapIn(staged[index], file.path)
		swaps = append(swaps, done)
		if err != nil {
			return findings.rollBack(group, swaps, err)
		}
	}
	for _, done := range swaps {
		findings.discard(done.backup)
	}
	return nil
}

// stage writes the library's bytes to a temporary file in the target's
// own directory, so moving it in is a rename on one filesystem. An
// existing target is opened for writing first: doctor never wrote over
// a read-only file, and renaming over one would. A file to remove has
// nothing to stage, and the empty path says so. A file it could not
// finish writing is returned with the error, for the caller to delete.
func stage(file vendoredFile) (string, error) {
	directory := filepath.Dir(file.path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", err
	}
	if target, err := os.OpenFile(file.path, os.O_WRONLY, 0); err == nil {
		target.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if file.remove {
		return "", nil
	}
	temporary, err := os.CreateTemp(directory, "."+file.name+".new-*")
	if err != nil {
		return "", err
	}
	_, err = temporary.Write(file.lib)
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(temporary.Name(), 0o644)
	}
	return temporary.Name(), err
}

// swap is what one member's move changed. backup holds the original
// until the whole group is in; it is empty when there was no original,
// and then placed says whether the new file now stands where nothing
// stood, which a rollback removes rather than restoring anything.
type swap struct {
	target string
	backup string
	placed bool
}

// swapIn moves the original aside to a backup name no other file has,
// so neither a file the app keeps nor an earlier run's leftover can be
// overwritten, deleted or restored in its place. With nothing staged,
// the file is removed: its backup is all that is left.
func (findings *report) swapIn(staged, target string) (swap, error) {
	done := swap{target: target}
	if _, err := os.Lstat(target); err == nil {
		backup, err := reserveBackup(target)
		if err != nil {
			return done, err
		}
		if err := findings.move(target, backup); err != nil {
			findings.discard(backup)
			return done, err
		}
		done.backup = backup
	}
	if staged == "" {
		return done, nil
	}
	if err := findings.move(staged, target); err != nil {
		return done, err
	}
	done.placed = true
	return done, nil
}

func reserveBackup(target string) (string, error) {
	reserved, err := os.CreateTemp(filepath.Dir(target),
		"."+filepath.Base(target)+".old-*")
	if err != nil {
		return "", err
	}
	reserved.Close()
	return reserved.Name(), nil
}

// rollBack puts every original back. A restore that fails keeps its
// backup, and the error names it, because a message saying the files
// are as they were would then send nobody to look for them.
func (findings *report) rollBack(
	group []vendoredFile, swaps []swap, cause error,
) error {
	var failures []error
	var kept []string
	for _, done := range swaps {
		switch {
		case done.backup != "":
			if err := findings.move(done.backup, done.target); err != nil {
				failures = append(failures, err)
				kept = append(kept, rel(findings.dir, done.backup))
			}
		case done.placed:
			if err := os.Remove(done.target); err != nil {
				failures = append(failures, err)
			}
		}
	}
	if len(failures) == 0 {
		return groupError(group, cause)
	}
	return restoreError(group, cause, errors.Join(failures...), kept)
}

func (findings *report) move(from, to string) error {
	if findings.rename != nil {
		return findings.rename(from, to)
	}
	return os.Rename(from, to)
}

// groupError names every file in the group, so the person knows which
// were kept as they were and not only the one that failed.
func groupError(group []vendoredFile, err error) error {
	switch len(group) {
	case 1:
		return fmt.Errorf("write %s: %w", group[0].name, err)
	case 2:
		return fmt.Errorf("write %s: %w; both are as they were",
			names(group), err)
	}
	return fmt.Errorf(doctorUpgradeFailed, names(group), err)
}

// doctorUpgradeFailed is -fix's error when the files it changes
// together could not all be changed. It is user-facing copy, so a
// change goes through the copy review.
const doctorUpgradeFailed = "write %s: %w; all are as they were"

// names lists the group's files as a sentence does.
func names(group []vendoredFile) string {
	var list []string
	for _, file := range group {
		list = append(list, file.name)
	}
	last := len(list) - 1
	if last < 1 {
		return strings.Join(list, "")
	}
	return strings.Join(list[:last], ", ") + " and " + list[last]
}

func restoreError(
	group []vendoredFile, cause, restore error, kept []string,
) error {
	written := names(group)
	if len(kept) == 0 {
		return fmt.Errorf("write %s: %w; restoring failed (%v)",
			written, cause, restore)
	}
	return fmt.Errorf("write %s: %w; restoring failed (%v): "+
		"the originals are at %s", written, cause, restore,
		strings.Join(kept, " and "))
}
