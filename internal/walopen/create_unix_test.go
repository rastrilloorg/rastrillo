//go:build unix

package walopen_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// openUmask lets a new file have every mode it is made with, so that the
// test does not depend on the umask of who runs it.
func openUmask(t *testing.T) {
	t.Helper()
	before := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(before) })
}

func modesIn(t *testing.T, dir string) map[string]fs.FileMode {
	t.Helper()
	modes := map[string]fs.FileMode{}
	for _, name := range filesIn(t, dir) {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().IsRegular() {
			modes[name] = info.Mode().Perm()
		}
	}
	return modes
}

// An app's database holds its sessions, and SQLite makes the file for every
// user of the machine to read.
func TestANewDatabaseIsForItsOwnerOnly(t *testing.T) {
	openUmask(t)
	for name, open := range writers {
		for form, path := range map[string]string{
			"path":                    "%/app.db",
			"options":                 "%/app.db?_pragma=cache_size(-99)",
			"URI":                     "file:%/app.db",
			"URI with a percent sign": "file:%/100%.db",
			"URI with a host":         "file://localhost%/a%70p.db?mode=rwc#x",
			"link":                    "%/link",
		} {
			t.Run(name+"/"+form, func(t *testing.T) {
				dir := t.TempDir()
				err := os.Symlink("app.db", filepath.Join(dir, "link"))
				if err != nil {
					t.Fatal(err)
				}
				if err := open(t, inDir(dir, path)); err != nil {
					t.Fatal(err)
				}
				modes := modesIn(t, dir)
				for file, mode := range modes {
					if mode != 0o600 {
						t.Errorf("%s has mode %o, want 600", file, mode)
					}
				}
				if len(modes) != 3 {
					t.Errorf("files %v, want the database, its -wal and "+
						"its -shm", modes)
				}
			})
		}
	}
}

// inDir puts dir where path starts with a "%", after its scheme and host.
func inDir(dir, path string) string {
	at := slices.Index([]byte(path), '%')
	return path[:at] + dir + path[at+1:]
}

func TestADatabaseThatIsThereKeepsItsMode(t *testing.T) {
	openUmask(t)
	for name, open := range writers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "app.db")
			newDatabase(t, path)
			if err := os.Chmod(path, 0o640); err != nil {
				t.Fatal(err)
			}
			if err := open(t, path); err != nil {
				t.Fatal(err)
			}
			for file, mode := range modesIn(t, dir) {
				if mode != 0o640 {
					t.Errorf("%s has mode %o, want 640", file, mode)
				}
			}
		})
	}
}
