package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// printFile puts a held file's note directly under its own line, where
// someone reading the report for that file will find it.
func (findings *report) printFile(output io.Writer, file vendoredFile) {
	line := func(format string, arguments ...any) {
		fmt.Fprintf(output, format+"\n", arguments...)
	}
	switch file.state {
	case fileOK:
		line("  ok       %s", file.name)
	case fileMine:
		line("  yours    %s (recorded as a deliberate edit in %s)",
			file.name, findings.pinFile)
	case fileRemoved:
		line("  yours    %s (removed on purpose, recorded in %s)",
			file.name, findings.pinFile)
	case fileUnknownTheme:
		line("  yours    %s (%s — a theme of your own is supported, "+
			"so nothing is compared)", file.name, findings.themeFrom)
	case fileAbsent:
		line("  absent   %s (the library ships %s; deleting one you do "+
			"not use is supported)", file.name, size(len(file.lib)))
	case fileUnreadable:
		line("  error    %s: %v", file.name, file.err)
	case fileDiffers:
		line("  drift    %s", file.name)
		for _, difference := range describeDiff(file.app, file.lib) {
			line("             %s", difference)
		}
	}
	if partner := findings.heldBy(file, false); partner != "" {
		line("             --fix leaves this file alone: %s",
			findings.pairNote(file.name, partner))
	}
}

// fixSummary puts the layout advice after the file lines, because it
// is about the files --fix has just left.
func (findings *report) fixSummary(
	output io.Writer, force bool, wrote []vendoredFile, skipped int,
) error {
	fmt.Fprintln(output)
	findings.adviseFiestaJS(output, force)
	findings.printAfterFix(output)
	changed, drew := len(findings.upgradeChanges()), len(findings.icons)
	if len(wrote) == 0 && changed == 0 && drew == 0 {
		fmt.Fprintf(output, "Nothing re-copied (%s left alone).\n",
			plural(skipped, "file"))
		if skipped > 0 {
			return nil
		}
		return findings.exit()
	}
	if len(wrote) > 0 {
		fmt.Fprintln(output, findings.wroteSummary(wrote))
	}
	if drew > 0 {
		fmt.Fprintf(output, doctorDrew+"\n", plural(drew, "file"))
	}
	if changed > 0 {
		fmt.Fprintf(output, doctorFixedUpgraded+"\n",
			plural(changed, "file"))
	}
	if len(wrote) == 0 {
		fmt.Fprintln(output, doctorReadTheDiff)
	}
	return nil
}

// wroteSummary counts a file that was not there apart from one written
// over: an upgrade writes Fiesta 2's new files, and calling them
// re-copied sends the reader looking for a copy that was never there.
func (findings *report) wroteSummary(wrote []vendoredFile) string {
	added := 0
	for _, file := range wrote {
		if file.state == fileAbsent || file.state == fileRemoved {
			added++
		}
	}
	recopied := len(wrote) - added
	switch {
	case recopied == 0:
		return fmt.Sprintf(doctorWroteSummary, plural(added, "file"),
			findings.cliVersion)
	case added == 0:
		return fmt.Sprintf(doctorRecopiedSummary,
			plural(recopied, "file"), findings.cliVersion)
	}
	return fmt.Sprintf(doctorWroteAndRecopiedSummary, plural(added, "file"),
		plural(recopied, "file"), findings.cliVersion)
}

// editedNote is what -fix says about an edit it made.
func (findings *report) editedNote(file vendoredFile) string {
	note, ok := findings.headNotes[file.path]
	switch {
	case ok:
		return note.done
	case slices.Contains(findings.signedIn, file.path):
		return doctorEditedSignedIn
	case strings.HasSuffix(file.name, "_test.go"):
		return doctorEditedTest
	}
	return doctorEditedLayout
}

// printWritten says what --fix wrote over: a person owns these files,
// so each line says whether one was missing, removed or re-copied, or
// what Fiesta 2 had --fix remove or edit.
func (findings *report) printWritten(output io.Writer, file vendoredFile) {
	path := rel(findings.dir, file.path)
	switch {
	case file.remove:
		fmt.Fprintf(output, "  removed     %s (%s)\n", path,
			doctorRemovedCopy)
	case file.state == fileEdited:
		fmt.Fprintf(output, "  edited      %s (%s)\n", path,
			findings.editedNote(file))
	case file.state == fileAbsent:
		fmt.Fprintf(output, "  wrote       %s (%s, was missing)\n",
			path, size(len(file.lib)))
	case file.state == fileRemoved:
		fmt.Fprintf(output, "  wrote       %s (%s, was removed)\n",
			path, size(len(file.lib)))
	default:
		fmt.Fprintf(output, "  re-copied   %s (%s -> %s)\n",
			path, size(len(file.app)), size(len(file.lib)))
	}
}
