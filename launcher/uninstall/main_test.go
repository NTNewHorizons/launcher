package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func setup(t *testing.T) (root, home string) {
	top := t.TempDir()
	root, home = filepath.Join(top, "NTNH Launcher"), filepath.Join(top, appName+" Data")
	for _, p := range []string{
		"launcher/state.json", "launcher/bases/x", "engine/a/b", "java/8/bin/java", "assets/objects/00/x", "accounts.json", "logs/l",
		"instances/NTNH/mmc-pack.json", "instances/NTNH/.minecraft/mods/a.jar", "instances/NTNH/.minecraft/options.txt",
		"instances/NTNH/.minecraft/saves/Base/level.dat", "instances/NTNH/.minecraft/screenshots/1.png",
		"instances/NTNH-Testing/.minecraft/config/a.cfg", "instances/instgroups.json",
		"World backups/Base/1.zip", "World backups/Old/1.zip", programs[0], programs[1], programs[0] + ".abc.old-launcher",
	} {
		put(t, filepath.Join(root, p))
	}
	put(t, filepath.Join(home, "seen.json"))
	return
}

func put(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func files(root string) string {
	var l []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(root, p)
			l = append(l, filepath.ToSlash(r))
		}
		return nil
	})
	sort.Strings(l)
	return strings.Join(l, " ")
}

func TestUninstall(t *testing.T) {
	root, home := setup(t)
	if got := strings.Join(worlds(root), ","); got != "Base,Old" {
		t.Error(got)
	}
	if left := uninstall(root, home, false); left != nil || exists(root) || exists(home) {
		t.Error(left, files(root))
	}
}

func TestKeepWorlds(t *testing.T) {
	root, home := setup(t)
	if left := uninstall(root, home, true); left != nil || exists(home) {
		t.Error(left)
	}
	want := "World backups/Base/1.zip World backups/Old/1.zip instances/NTNH/.minecraft/saves/Base/level.dat instances/NTNH/.minecraft/screenshots/1.png"
	if got := files(root); got != want {
		t.Error(got)
	}
	if exists(filepath.Join(root, "instances", "NTNH-Testing")) {
		t.Error("left an empty folder")
	}
}

// Whatever the launcher did not make stays, also in a folder it shares with something else.
func TestOthersStay(t *testing.T) {
	root, home := setup(t)
	for _, p := range []string{"my notes.txt", "server test/world/level.dat", "instances/Other/.minecraft/saves/W/level.dat", programs[0] + " TEST"} {
		put(t, filepath.Join(root, p))
	}
	out := filepath.Join(t.TempDir(), "elsewhere")
	put(t, filepath.Join(out, "precious"))
	mc := filepath.Join(root, "instances", "NTNH-Testing", ".minecraft")
	os.RemoveAll(mc)
	linked := os.Symlink(out, mc) == nil
	if linked {
		os.Symlink(out, filepath.Join(root, "java", "link"))
	}
	uninstall(root, home, true)
	uninstall(root, home, false)
	want := []string{"instances/Other/.minecraft/saves/W/level.dat", "my notes.txt", programs[0] + " TEST", "server test/world/level.dat"}
	sort.Strings(want)
	if got := files(root); got != strings.Join(want, " ") {
		t.Error(got)
	}
	if !exists(filepath.Join(out, "precious")) {
		t.Error("followed a link")
	}
}

func TestFindRoot(t *testing.T) {
	root, home := setup(t)
	if got := findRoot(home, t.TempDir(), nil); got != "" {
		t.Error(got)
	}
	q := strings.ReplaceAll(root, `\`, `\\`)
	os.WriteFile(filepath.Join(home, "where.json"), []byte(`{"root":"`+q+`"}`), 0o644)
	for _, here := range []string{t.TempDir(), root} {
		if got := findRoot(home, here, nil); got != root {
			t.Error(got)
		}
	}
	os.RemoveAll(filepath.Join(root, "launcher"))
	if got := findRoot(home, root, []string{"--root", root}); got != "" {
		t.Error(got)
	}
}

func TestOtherInstallKeepsItsData(t *testing.T) {
	root, home := setup(t)
	other := filepath.Join(t.TempDir(), "NTNH Launcher")
	put(t, filepath.Join(other, "launcher", "state.json"))
	q := strings.ReplaceAll(other, `\`, `\\`)
	os.WriteFile(filepath.Join(home, "where.json"), []byte(`{"root":"`+q+`"}`), 0o644)
	uninstall(root, home, false)
	if exists(root) || !exists(filepath.Join(home, "seen.json")) || findRoot(home, t.TempDir(), nil) != other {
		t.Error("the other install lost its data")
	}
}
