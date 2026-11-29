package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Only what root put there is trusted without being named: not a file
// of another account's, one others may write, or a link to one.
func TestRootsOwn(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "vault.crt")
	os.WriteFile(mine, []byte("x"), 0o644)
	link := filepath.Join(dir, "link.crt")
	os.Symlink("/etc/hosts", link)
	for _, p := range []string{filepath.Join(dir, "none"), link, dir} {
		if rootsOwn(p) {
			t.Errorf("%s was trusted", p)
		}
	}
	if os.Getuid() != 0 && rootsOwn(mine) {
		t.Error("a file of an ordinary account's was trusted")
	}
	if os.Getuid() == 0 {
		os.Chmod(dir, 0o755)
		if !rootsOwn(mine) {
			t.Error("root's own file in root's own directory was not trusted")
		}
		os.Chmod(mine, 0o666)
		if rootsOwn(mine) {
			t.Error("a file anybody may write was trusted")
		}
	}
}
