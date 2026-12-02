package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// The lines doctor prints for a Fiesta 1 file still in static/. They
// are user-facing copy, so a change goes through the copy review.
const (
	doctorRetiredUnreadable = `Fiesta 2 no longer uses static/%s. ` +
		`rastrillo doctor could not read it (%v), so it stays.`
	doctorRetiredUnchanged = `Fiesta 2 no longer uses static/%s. ` +
		`It is unchanged, so rastrillo doctor -fix removes it.`
	doctorRetiredLinked = `Fiesta 2 no longer uses static/%s. It ` +
		`stays while a template links it.`
	doctorRetiredUnread = `Fiesta 2 no longer uses static/%s. It ` +
		`stays because rastrillo doctor could not read every template.`
	doctorRetiredChanged = `Fiesta 2 no longer uses static/%s. It ` +
		`differs from every copy Rastrillo wrote, so it stays. ` +
		doctorRetiredReplaced
	doctorRetiredMine = `Fiesta 2 no longer uses static/%s. Your ` +
		`app marks it as its own, so it stays. ` + doctorRetiredReplaced
	doctorRetiredReplaced = `Fiesta 2 replaces tokens.css with ` +
		`core.css and extras.css, and replaces shell.css with one file ` +
		`for each shell: shell-console.css, shell-sidebar.css or ` +
		`shell-topbar.css. Copy any changes you need into the new ` +
		`files, then delete the old file.`
)

// retiredNames are the files Fiesta 1 vendored that Fiesta 2 replaced.
var retiredNames = []string{"tokens.css", "shell.css"}

type retiredState int

const (
	// retiredUnchanged: the bytes are a copy some release vendored.
	retiredUnchanged retiredState = iota
	// retiredChanged: the bytes match no release.
	retiredChanged
	// retiredMine: the app recorded the name as its own.
	retiredMine
	// retiredUnreadable: the file exists but could not be read, so
	// nothing is known about it and it must stay.
	retiredUnreadable
)

// retiredFile is a file Fiesta 1 vendored and Fiesta 2 replaced.
type retiredFile struct {
	name, path string
	state      retiredState
	err        error // why the file was unreadable
}

// findRetired lists the retired files present in staticDir. A file the
// app recorded as its own is never unchanged, whatever its bytes: the
// record is the app saying not to touch it.
func findRetired(staticDir string, mine map[string]bool) []retiredFile {
	var found []retiredFile
	for _, name := range retiredNames {
		path := filepath.Join(staticDir, name)
		content, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			found = append(found,
				retiredFile{name, path, retiredUnreadable, err})
			continue
		}
		state := retiredChanged
		switch {
		case mine[name]:
			state = retiredMine
		case isRetiredCopy(name, content):
			state = retiredUnchanged
		}
		found = append(found, retiredFile{name, path, state, nil})
	}
	return found
}

// isRetiredCopy reports whether content is a copy of the retired file
// name that some Rastrillo release vendored.
func isRetiredCopy(name string, content []byte) bool {
	sum := sha256.Sum256(content)
	return retiredCopies[name][hex.EncodeToString(sum[:])]
}

// notePin records what the app's pin says and the retired files it
// protects, which need the pin's names.
func (findings *report) notePin(
	dir, staticDir, pinPath string, pin pinInfo,
) {
	findings.pinFile, findings.pinLegacy = rel(dir, pinPath), pin.legacy
	findings.retired = findRetired(staticDir, pin.mine)
}

// endFileList puts each retired file in the vendored files' list, not
// in the advice after it: the list is where a person looks to see what
// -fix does to static/, and a removal belongs beside the writes.
func (findings *report) endFileList(output io.Writer) {
	for _, file := range findings.retired {
		switch file.state {
		case retiredUnreadable:
			fmt.Fprintf(output, "  error    "+doctorRetiredUnreadable+"\n",
				file.name, file.err)
		case retiredUnchanged:
			line := doctorRetiredUnchanged
			switch {
			case findings.linked[file.name]:
				line = doctorRetiredLinked
			case findings.unread:
				line = doctorRetiredUnread
			}
			fmt.Fprintf(output, "  retired  "+line+"\n", file.name)
		case retiredMine:
			fmt.Fprintf(output, "  retired  "+doctorRetiredMine+"\n",
				file.name)
		default:
			fmt.Fprintf(output, "  retired  "+doctorRetiredChanged+"\n",
				file.name)
		}
	}
	fmt.Fprintln(output)
}
