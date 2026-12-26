package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlaceFor(t *testing.T) {
	d := t.TempDir()
	if !localFolder(d) { // Linux and Macs do not install into the folder for temporary files
		h, _ := os.UserHomeDir()
		var err error
		if d, err = os.MkdirTemp(h, "ntnh-test-*"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(d) })
	}
	ok := func(p, want string, found bool) {
		t.Helper()
		if g, err := placeFor(p); err != nil || g.Path != want || g.Found != found {
			t.Errorf("%s: %+v %v", p, g, err)
		}
	}
	empty, full, old := filepath.Join(d, "a"), filepath.Join(d, "b"), filepath.Join(d, "c")
	os.MkdirAll(empty, 0o755)
	os.MkdirAll(filepath.Join(full, "photos"), 0o755)
	os.MkdirAll(filepath.Join(old, "launcher"), 0o755)
	os.WriteFile(filepath.Join(old, "launcher", "state.json"), []byte(`{"packVersion":"2.16.0"}`), 0o644)
	ok(empty, empty, false)
	ok(full, filepath.Join(full, appName), false)
	ok(old, old, true)
	if l, _ := os.ReadDir(empty); len(l) != 0 {
		t.Error("the check left something behind")
	}
	t.Setenv("OneDrive", d)
	for _, p := range []string{"games", filepath.Join(d, "wow!"), filepath.Join(d, "x;y"), filepath.Join(d, strings.Repeat("deep", 30)), empty} {
		if g, err := placeFor(p); err == nil {
			t.Errorf("%s was let through: %+v", p, g)
		}
	}
}
