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

// A line that fleetreeve wrote is taken out again; what the line said is
// not written down for that.
func TestLineLeaves(t *testing.T) {
	t.Setenv("FLEETREEVE_STATE_DIR", t.TempDir())
	conf := filepath.Join(t.TempDir(), "app.conf")
	os.WriteFile(conf, []byte("a=1\nfound=yes\n"), 0o644)
	line := func(title, l string) *core.Resource {
		return res("line", title, map[string]any{"path": conf, "line": l}, nil, nil)
	}
	if _, _, err := runNamed(t, false, true, line("the password", "password=hunter2"), line("found", "found=yes")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(state.Dir(), "test.json")); strings.Contains(string(b), "hunter2") {
		t.Errorf("state holds the line: %s", b)
	}
	if _, sum, _ := runNamed(t, false, true); sum.Changed != 1 || sum.Forgotten != 1 || sum.Failed != 0 {
		t.Errorf("leave: %+v", sum)
	}
	if b, _ := os.ReadFile(conf); string(b) != "a=1\nfound=yes\n" {
		t.Errorf("file: %q", b)
	}
}

// What a resource says with `remove` decides what leaving means for it.
func TestRemoveAllAndNothing(t *testing.T) {
	t.Setenv("FLEETREEVE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	data, all, stay := filepath.Join(dir, "data"), filepath.Join(dir, "all"), filepath.Join(dir, "stay")
	mk := func(path, remove string) *core.Resource {
		r := res("file", path, map[string]any{"ensure": "directory"}, nil, nil)
		r.Remove = remove
		return r
	}
	if _, _, err := runNamed(t, false, true, mk(data, ""), mk(all, core.RemoveAll), mk(stay, core.RemoveNothing)); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{data, all} {
		os.WriteFile(filepath.Join(d, "records"), []byte("x"), 0o644)
	}
	got, sum, _ := runNamed(t, false, true)
	if sum.Changed != 1 || sum.Forgotten != 2 || sum.Failed != 0 {
		t.Errorf("leave: %+v %+v", sum, got)
	}
	if got["file["+data+"]"].Orphan != "keep" || got["file["+all+"]"].Orphan != "remove" || got["file["+stay+"]"].Orphan != "forget" {
		t.Errorf("leave: %+v", got)
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	if !exists(filepath.Join(data, "records")) || exists(all) || !exists(stay) {
		t.Errorf("data=%v all=%v stay=%v", exists(data), exists(all), exists(stay))
	}
}

// A resource of a module's type is taken away by the type's script, with
// the parameters the type names for it - also when the module no longer
// comes with the catalog, and without a parameter that held a secret.
func TestScriptTypeLeaves(t *testing.T) {
	t.Setenv("FLEETREEVE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	script := `#!/bin/sh
set -eu
file=$FLEETREEVE_TITLE
case $1 in
check)
    if [ "${FLEETREEVE_PARAM_ENSURE:-present}" = absent ]; then
        [ ! -e "$file" ] || echo "ensure: present -> absent"
    else
        [ -e "$file" ] || echo "ensure: absent -> present"
    fi ;;
apply)
    if [ "${FLEETREEVE_PARAM_ENSURE:-present}" = absent ]; then
        echo "token=${FLEETREEVE_PARAM_TOKEN-unset}" > "$file.removed"; rm -f "$file"
    else
        echo made > "$file"
    fi ;;
esac
`
	def := func(rm, all *core.Removal) map[string]*core.TypeDef {
		return map[string]*core.TypeDef{"acme.kv.thing": {
			Params: map[string]core.ParamDef{"ensure": {Default: "present"}, "token": {Required: true}},
			Script: script, Remove: rm, RemoveAll: all,
		}}
	}
	absent := &core.Removal{Mode: "params", Params: map[string]any{"ensure": "absent"}}
	thing := func(name, remove string) *core.Resource {
		r := res("acme.kv.thing", filepath.Join(dir, name), map[string]any{"token": "s3cret-value"}, nil, nil)
		r.Remove = remove
		return r
	}
	run := func(types map[string]*core.TypeDef, rs ...*core.Resource) (map[string]Result, Summary) {
		t.Helper()
		cat := &core.Catalog{Version: core.ProtocolVersion, Name: "test", Prune: true, Types: types, Resources: rs, Mask: []string{"s3cret-value"}}
		got := map[string]Result{}
		sum, err := Run(core.NewCtx(t.Context(), nil, false), cat, func(r Result) { got[r.ID] = r })
		if err != nil {
			t.Fatal(err)
		}
		return got, sum
	}
	exists := func(name string) bool { _, err := os.Lstat(filepath.Join(dir, name)); return err == nil }

	// Removed by the type's parameters, with the module gone from the catalog.
	run(def(absent, nil), thing("a", ""))
	if b, _ := os.ReadFile(filepath.Join(state.Dir(), "test.json")); strings.Contains(string(b), "s3cret-value") {
		t.Errorf("state holds the secret: %s", b)
	}
	if _, sum := run(nil); sum.Changed != 1 || sum.Failed != 0 || exists("a") {
		t.Errorf("leave: %+v, still there: %v", sum, exists("a"))
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.removed")); strings.TrimSpace(string(b)) != "token=" {
		t.Errorf("the removal was handed %q for the secret parameter", b)
	}
	st, _ := state.Load("test")
	if len(st.Resources) != 0 || len(st.Types) != 0 {
		t.Errorf("state not emptied: %+v %+v", st.Resources, st.Types)
	}

	// A type whose resources are data: kept, unless the resource says all.
	keep := &core.Removal{Mode: "keep"}
	run(def(keep, absent), thing("kept", ""), thing("all", core.RemoveAll), thing("left", core.RemoveNothing))
	got, sum := run(nil)
	if sum.Changed != 1 || sum.Forgotten != 2 || !exists("kept") || exists("all") || !exists("left") {
		t.Errorf("data: %+v kept=%v all=%v left=%v", sum, exists("kept"), exists("all"), exists("left"))
	}
	if got["acme.kv.thing["+filepath.Join(dir, "kept")+"]"].Orphan != "keep" {
		t.Errorf("kept: %+v", got)
	}

	// A type that leaves nothing behind.
	run(def(&core.Removal{Mode: "none"}, nil), thing("none", ""))
	if _, sum := run(nil); sum.Forgotten != 1 || sum.Changed != 0 || !exists("none") {
		t.Errorf("none: %+v", sum)
	}
}
