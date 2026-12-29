//go:build darwin && release

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The real programs are downloaded, unpacked and started. Only on GitHub, because it is 150 MB.
func TestMacPrograms(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("downloads 150 MB")
	}
	a := &App{root: t.TempDir()}
	if err := a.ensureEngine(context.Background(), &Task{}); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(a.root, "engine", "Freesm Launcher.app")
	if b, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		t.Errorf("the signature broke: %v %s", err, b)
	}
	if b, err := exec.Command(a.engineExe(), "--version").CombinedOutput(); err != nil {
		t.Errorf("freesm: %v %s", err, b)
	}
	for _, v := range []string{"8", "21", "25"} {
		if err := a.ensureJava(context.Background(), &Task{}, v); err != nil {
			t.Error(err)
		} else if b, err := exec.Command(a.javaExe(v), "-version").CombinedOutput(); err != nil {
			t.Errorf("java %s: %v %s", v, err, b)
		}
	}
}
