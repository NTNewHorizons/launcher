package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTakeOut(t *testing.T) {
	d := t.TempDir()
	prog := bytes.Repeat([]byte("launcher"), 1<<18)
	pack := filepath.Join(d, "a.zip")
	f, _ := os.Create(pack)
	z := zip.NewWriter(f)
	for n, b := range map[string][]byte{"Read me.txt": []byte("hi"), "../x.exe": prog, "x.exe": prog, "small.exe": []byte("no")} {
		w, _ := z.Create(n)
		w.Write(b)
	}
	z.Close()
	f.Close()
	to := filepath.Join(d, "out")
	if err := takeOut(pack, "x.exe", to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); !bytes.Equal(b, prog) {
		t.Fatal("wrong program")
	}
	for _, n := range []string{"gone.exe", "small.exe"} {
		if takeOut(pack, n, to) == nil {
			t.Errorf("%s was accepted", n)
		}
	}
	b, _ := os.ReadFile(pack)
	s := sha256.Sum256(b)
	if err := checkSum(pack, hex.EncodeToString(s[:])); err != nil {
		t.Error(err)
	}
	if checkSum(pack, strings.Repeat("0", 64)) == nil {
		t.Error("a wrong sum was accepted")
	}
}

// The test program stands in for a launcher that is running while it is replaced.
func TestReplaceRunning(t *testing.T) {
	if os.Getenv("NTNH_WAIT") != "" {
		os.Stdout.WriteString("up\n")
		os.Stdin.Read(make([]byte, 1))
		os.Exit(0)
	}
	me, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	run := filepath.Join(d, "NTNH Launcher.exe")
	if err := copyFile(me, run); err != nil {
		t.Fatal(err)
	}
	os.Chmod(run, 0o755)
	c := exec.Command(run, "-test.run=TestReplaceRunning")
	c.Env = append(os.Environ(), "NTNH_WAIT=1")
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); c.Wait() }()
	out.Read(make([]byte, 3))
	next := filepath.Join(d, "fresh")
	os.WriteFile(next, []byte("new one"), 0o644)
	is := func(want bool) {
		t.Helper()
		b, _ := os.ReadFile(run)
		if (string(b) == "new one") != want {
			t.Fatal("wrong program in place")
		}
	}
	back, err := putLauncher(next, run)
	if err != nil {
		t.Fatal(err)
	}
	is(true)
	back()
	is(false)
	for i := 0; i < 2; i++ { // the second time, the first old one is still running
		if _, err := putLauncher(next, run); err != nil {
			t.Fatal(err)
		}
		is(true)
	}
	if _, err := putLauncher(filepath.Join(d, "none"), run); err == nil {
		t.Error("a missing program was put in place")
	}
	is(true)
}
