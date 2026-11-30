package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nxtw/fleetreeve/internal/core"
	"github.com/nxtw/fleetreeve/internal/state"
)

// A command that says how it is undone is undone when it leaves the
// manifest - on a host where fleetreeve ran it, not where its work was
// there already.
func TestExecUndo(t *testing.T) {
	t.Setenv("FLEETREEVE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	made, found := filepath.Join(dir, "made"), filepath.Join(dir, "found")
	os.WriteFile(found, nil, 0o644)
	install := func(path string) *core.Resource {
		return res("exec", "install "+path, map[string]any{"command": "touch " + path, "creates": path, "undo": "rm -f " + path}, nil, nil)
	}
	plain := res("exec", "no undo", map[string]any{"command": "true", "unless": "true"}, nil, nil)
	if _, sum, err := runNamed(t, false, true, install(made), install(found), plain); err != nil || sum.Changed != 1 {
		t.Fatalf("apply: %+v %v", sum, err)
	}
	// A second run is how a host learns of an undo that was added later:
	// what counts is that fleetreeve ran the command once.
	if _, sum, _ := runNamed(t, false, true, install(made), install(found), plain); sum.Changed != 0 {
		t.Fatalf("second run: %+v", sum)
	}
	st, _ := state.Load("test")
	if !st.Resources["exec[install "+made+"]"].Created || st.Resources["exec[install "+found+"]"].Created {
		t.Fatalf("state: %+v %+v", st.Resources["exec[install "+made+"]"], st.Resources["exec[install "+found+"]"])
	}

	got, sum, _ := runNamed(t, true, true)
	if sum.Pending != 1 || sum.Forgotten != 2 || got["exec[install "+made+"]"].Orphan != "remove" {
		t.Errorf("plan: %+v %+v", sum, got)
	}
	if _, sum, _ = runNamed(t, false, true); sum.Changed != 1 || sum.Failed != 0 {
		t.Errorf("leave: %+v", sum)
	}
	if _, err := os.Lstat(made); err == nil {
		t.Error("what the command made is still there")
	}
	if _, err := os.Lstat(found); err != nil {
		t.Error("what was there before fleetreeve was removed")
	}
	if st, _ = state.Load("test"); len(st.Resources) != 0 {
		t.Errorf("state not emptied: %+v", st.Resources)
	}
}

// A directory fleetreeve made is removed with what fleetreeve put in it, and
// left when something else is in it.
func TestDirectoryWithOthersFilesIsKept(t *testing.T) {
	t.Setenv("FLEETREEVE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	conf, data := filepath.Join(dir, "conf"), filepath.Join(dir, "data")
	all := []*core.Resource{
		res("file", conf, map[string]any{"ensure": "directory"}, nil, nil),
		res("file", filepath.Join(conf, "app.conf"), map[string]any{"content": "a"}, nil, nil),
		res("file", data, map[string]any{"ensure": "directory"}, nil, nil),
	}
	if _, _, err := runNamed(t, false, true, all...); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(data, "records"), []byte("x"), 0o644)

	// A plan says the same as the run will do.
	for _, plan := range []bool{true, false} {
		got, sum, _ := runNamed(t, plan, true)
		if got["file["+data+"]"].Orphan != "keep" || sum.Forgotten != 1 || sum.Failed != 0 || sum.Pending+sum.Changed != 2 {
			t.Errorf("plan=%v: %+v %+v", plan, sum, got)
		}
	}
	if _, err := os.Lstat(conf); err == nil {
		t.Error("the directory with only fleetreeve's file in it is still there")
	}
	if _, err := os.Lstat(filepath.Join(data, "records")); err != nil {
		t.Error("files that were not fleetreeve's are gone")
	}
	if st, _ := state.Load("test"); len(st.Resources) != 0 {
		t.Errorf("state not emptied: %+v", st.Resources)
	}
}

// What an exec is handed in env is not written down with its undo.
func TestExecUndoKeepsNoEnv(t *testing.T) {
	t.Setenv("FLEETREEVE_STATE_DIR", t.TempDir())
	made := filepath.Join(t.TempDir(), "made")
	r := res("exec", "install", map[string]any{"command": "touch " + made, "creates": made, "undo": "rm -f " + made,
		"env": map[string]string{"TOKEN": "s3cret-value"}}, nil, nil)
	if _, _, err := runNamed(t, false, true, r); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(state.Dir(), "test.json")); len(b) == 0 || strings.Contains(string(b), "s3cret-value") {
		t.Errorf("state: %s", b)
	}
}
