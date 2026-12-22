package dump

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/radix29/pgmo"
)

// A directory named with a trailing separator, as a shell completes it, is
// the directory: the staging one goes beside it, not inside.
func TestDumpToADirectoryWithATrailingSeparator(t *testing.T) {
	c := fakeDump(t, false)
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{empty, filepath.Join(dir, "new")} {
		if _, err := c.Dump(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 180000, "db",
			DumpOptions{Format: FormatDirectory, Path: d + string(filepath.Separator)}); err != nil {
			t.Errorf("%s: %v", d, err)
		}
		if b, _ := os.ReadFile(filepath.Join(d, "toc.dat")); string(b) != "dumped\n" {
			t.Errorf("%s: toc %q", d, b)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("left in the folder: %v", entries)
	}
}

// A destination that is a symbolic link stays one: the dump goes where it
// points, maybe another disk.
func TestDumpFollowsASymbolicLink(t *testing.T) {
	c := fakeDump(t, false)
	target, links := t.TempDir(), t.TempDir()
	file, folder := filepath.Join(target, "db.dump"), filepath.Join(target, "db")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		format        Format
		target, wrote string
	}{{FormatCustom, file, file}, {FormatDirectory, folder, filepath.Join(folder, "toc.dat")}} {
		link := filepath.Join(links, tc.format.String())
		if err := os.Symlink(tc.target, link); err != nil {
			t.Skip(err) // Windows without the privilege
		}
		res, err := c.Dump(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 180000, "db",
			DumpOptions{Format: tc.format, Path: link})
		if err != nil {
			t.Fatal(err)
		}
		if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s: the link was replaced: %v, %v", tc.format, st, err)
		}
		if b, _ := os.ReadFile(tc.wrote); string(b) != "dumped\n" || res.Bytes != 7 {
			t.Errorf("%s: %q, %d bytes", tc.format, b, res.Bytes)
		}
	}
	if entries, _ := os.ReadDir(target); len(entries) != 2 {
		t.Errorf("left beside the target: %v", entries)
	}
}
