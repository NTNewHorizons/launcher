//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

var programs = []string{appName, "uninstall"}

func userHome() string { d, _ := os.UserHomeDir(); return d }

func dataHome() string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(userHome(), "Library", "Application Support")
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(userHome(), ".local", "share")
}

func homeDir() string { return filepath.Join(dataHome(), appName+" Data") }

func shortcuts(root string) []string {
	if runtime.GOOS == "darwin" {
		if p := filepath.Join(userHome(), "Applications", appName+".app"); exists(p) {
			return []string{p}
		}
		return nil
	}
	p := filepath.Join(dataHome(), "applications", "ntnh-launcher.desktop")
	if b, err := os.ReadFile(p); err != nil || !bytes.Contains(b, []byte(root+"/")) {
		return nil
	}
	return []string{p}
}

func moveOut(exe, root string) bool { return false }

func running(root string) (l []string) {
	b, _ := exec.Command("ps", "-axo", "pid=,command=").Output()
	for _, s := range strings.Split(string(b), "\n") {
		pid, c, _ := strings.Cut(strings.TrimSpace(s), " ")
		c = strings.TrimSpace(c)
		n, _ := strconv.Atoi(pid)
		switch {
		case n == 0 || n == os.Getpid():
		case strings.HasPrefix(c, filepath.Join(root, "java")+"/"):
			l = append(l, "Minecraft")
		case strings.HasPrefix(c, filepath.Join(root, "engine")+"/"):
			l = append(l, "Freesm Launcher")
		case strings.HasPrefix(c, filepath.Join(root, appName)), strings.Contains(c, appName+".app/Contents/MacOS/"+appName):
			l = append(l, appName)
		}
	}
	return
}

func have(n string) bool { _, err := exec.LookPath(n); return err == nil }

func terminal() bool {
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func script(code string, args ...string) (string, error) {
	b, err := exec.Command("/usr/bin/osascript", append([]string{"-e", "on run argv", "-e", code, "-e", "end run"}, args...)...).Output()
	return strings.TrimSpace(string(b)), err
}

func choose(head, text string, opts []option) int {
	full := head + "\n\n" + text
	for _, o := range opts {
		if o.note != "" {
			full += "\n\n" + o.label + ": " + o.note
		}
	}
	got := ""
	last := opts[len(opts)-1].label
	switch {
	case runtime.GOOS == "darwin":
		code := `return button returned of (display dialog (item 1 of argv) with title (item 2 of argv) buttons {"Cancel", item 3 of argv} cancel button 1)`
		if len(opts) == 2 {
			code = `return button returned of (display dialog (item 1 of argv) with title (item 2 of argv) buttons {"Cancel", item 3 of argv, item 4 of argv} default button 3 cancel button 1)`
		}
		a := []string{full, appName, last}
		if len(opts) == 2 {
			a = append(a, opts[0].label)
		}
		got, _ = script(code, a...)
	case os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" && have("zenity"):
		a := []string{"--question", "--no-markup", "--title", appName, "--text", full, "--ok-label", opts[0].label, "--cancel-label", "Cancel"}
		if len(opts) == 2 {
			a = append(a, "--extra-button", last)
		}
		b, err := exec.Command("zenity", a...).Output()
		if got = strings.TrimSpace(string(b)); err == nil {
			got = opts[0].label
		}
	case os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" && have("kdialog"):
		a := []string{"--title", appName, "--warningcontinuecancel", full, "--continue-label", opts[0].label}
		if len(opts) == 2 {
			a = []string{"--title", appName, "--warningyesnocancel", full, "--yes-label", opts[0].label, "--no-label", last}
		}
		err := exec.Command("kdialog", a...).Run()
		if e, ok := err.(*exec.ExitError); err == nil {
			got = opts[0].label
		} else if ok && e.ExitCode() == 1 && len(opts) == 2 {
			got = last
		}
	case terminal():
		fmt.Println(full + "\n")
		for i, o := range opts {
			fmt.Printf("%d. %s\n", i+1, o.label)
		}
		fmt.Print("Type a number, or press Enter to cancel: ")
		s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 1 && n <= len(opts) {
			return n - 1
		}
	default:
		fmt.Fprintln(os.Stderr, "Run this in a terminal.")
	}
	for i, o := range opts {
		if got == o.label {
			return i
		}
	}
	return -1
}

func say(head, text string) {
	full := strings.TrimSpace(head + "\n\n" + text)
	switch {
	case runtime.GOOS == "darwin":
		script(`display dialog (item 1 of argv) with title (item 2 of argv) buttons {"Close"} default button 1`, full, appName)
	case os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" && have("zenity"):
		exec.Command("zenity", "--info", "--no-markup", "--title", appName, "--text", full).Run()
	case os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" && have("kdialog"):
		exec.Command("kdialog", "--title", appName, "--msgbox", full).Run()
	default:
		fmt.Println(full)
	}
}

func busy(head string, f func()) { fmt.Println(head); f() }
