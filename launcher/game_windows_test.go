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

// Only the Java of this install may ever be ended.
func TestEndGame(t *testing.T) {
	me, _ := os.Executable()
	mine, other := t.TempDir(), t.TempDir()
	run := func(dir string) *exec.Cmd {
		p := filepath.Join(dir, "java", "bin", "javaw.exe")
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := copyFile(me, p); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(p, "-test.run", "TestSleeper")
		c.Env = append(os.Environ(), "NTNH_SLEEP=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := time.Now().Add(-2 * time.Second)
	a, b := run(mine), run(other)
	defer b.Process.Kill()
	time.Sleep(time.Second)
	if !gameRunning(mine) || gameWindow(mine) || gameSince(mine).Before(before) {
		t.Fatal("not seen right", gameRunning(mine), gameWindow(mine), gameSince(mine))
	}
	endGame(mine)
	a.Wait()
	if gameRunning(mine) || !gameRunning(other) {
		t.Fatal("ended the wrong one", gameRunning(mine), gameRunning(other))
	}
}

// The player's own Java is outside the install, so it only counts while it works in the game's folder.
func TestOwnJavaGame(t *testing.T) {
	me, _ := os.Executable()
	root, elsewhere := t.TempDir(), t.TempDir()
	exe := filepath.Join(elsewhere, "bin", "javaw.exe")
	if err := copyFile(me, exe); err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(root, "instances", "NTNH", ".minecraft")
	os.MkdirAll(game, 0o755)
	run := func(dir string) *exec.Cmd {
		c := exec.Command(exe, "-test.run", "TestSleeper")
		c.Dir, c.Env = dir, append(os.Environ(), "NTNH_SLEEP=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	other := run(elsewhere)
	defer func() { other.Process.Kill(); other.Wait() }()
	time.Sleep(time.Second)
	if gameRunning(root) {
		t.Fatal("another program with the same Java was taken for the game")
	}
	mine := run(game)
	defer mine.Process.Kill()
	time.Sleep(time.Second)
	if !gameRunning(root) || gameSince(root).IsZero() {
		t.Fatal("the game was not seen")
	}
	endGame(root)
	mine.Wait()
	if gameRunning(root) || cwdOf(uint32(other.Process.Pid)) == "" {
		t.Fatal("ended the wrong one")
	}
}
