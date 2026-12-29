//go:build (linux || darwin) && release

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSleeper(t *testing.T) {
	if os.Getenv("NTNH_SLEEP") != "" {
		time.Sleep(60 * time.Second)
	}
}

// The player's own Java is outside the install, so it only counts while it works in the game's folder.
func TestOwnJavaGame(t *testing.T) {
	me, _ := os.Executable()
	root, elsewhere := t.TempDir(), t.TempDir()
	exe := filepath.Join(elsewhere, "bin", javaFile)
	if err := copyFile(me, exe); err != nil {
		t.Fatal(err)
	}
	os.Chmod(exe, 0o755)
	game := filepath.Join(root, "instances", "NTNH", ".minecraft")
	os.MkdirAll(game, 0o755)
	run := func(dir string) *exec.Cmd {
		c := exec.Command(exe, "-test.run", "TestSleeper")
		c.Dir, c.Env = dir, append(os.Environ(), "NTNH_SLEEP=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		go c.Wait()
		return c
	}
	defer run(elsewhere).Process.Kill()
	time.Sleep(time.Second)
	if gameRunning(root) {
		t.Fatal("another program with the same Java was taken for the game")
	}
	defer run(game).Process.Kill()
	time.Sleep(time.Second)
	if !gameRunning(root) {
		t.Fatal("the game was not seen")
	}
	endGame(root)
	if gameRunning(root) {
		t.Fatal("the game was not ended")
	}
}
