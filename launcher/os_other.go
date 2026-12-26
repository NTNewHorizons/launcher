//go:build !windows && !(linux && release) && !(darwin && release)

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Everything here only exists to test the launcher outside Windows.

type window struct{}

func (window) minimize() {}
func (window) restore()  {}
func (window) close()    {}

func homeDir() string                   { return filepath.Join(os.Getenv("NTNH_HOME"), "home") }
func fatal(s string)                    { fmt.Println(s); os.Exit(1) }
func showWindow(a *App, u string)       { fmt.Println(u); select {} }
func (a *App) siteWindow(u string) bool { return false }
func totalRAM() int                     { return 32680 }
func freeSpace(string) int64            { return 200 << 30 }
func openPath(p string)                 { logf("open %s", p) }
func reveal(p string)                   { logf("reveal %s", p) }
func downloads() string                 { return homeDir() }
func settleIn(root string, s bool)      {}
func running(root string) (bool, bool) {
	return exists(filepath.Join(root, "fake-engine")), exists(filepath.Join(root, "fake-game"))
}
func endEngine(root string)         { os.Remove(filepath.Join(root, "fake-engine")) }
func engineWindow(root string) bool { return exists(filepath.Join(root, "fake-window")) }
func gameWindow(root string) bool   { return exists(filepath.Join(root, "fake-game-window")) }
func endGame(root string)           { os.Remove(filepath.Join(root, "fake-game")) }
func gameSince(root string) time.Time {
	if st, err := os.Stat(filepath.Join(root, "fake-game")); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}
func gameRunning(root string) bool { _, g := running(root); return g }

type Drive struct {
	Letter string `json:"letter"`
	Free   int64  `json:"free"`
	Path   string `json:"path"`
}

func drives() []Drive {
	return []Drive{{"C", 61 << 30, `C:\Users\you\AppData\Local\NTNH Launcher`}, {"E", 812 << 30, `E:\NTNH Launcher`}}
}
func installRoot(l string) string { return filepath.Join(os.Getenv("NTNH_HOME"), "NTNH Launcher") }
func instanceFolders() []string   { return []string{filepath.Join(os.Getenv("NTNH_HOME"), "Instances")} }

func localFolder(p string) bool                       { return true }
func pickFolder(a *App, title string) (string, error) { return os.Getenv("NTNH_PICK"), nil }

const javaFile = "javaw.exe"

// Closing the sign-in window can be seen here.
const leftoverWait, signInHint = 8, ""

func engineOpen(root string) bool { return engineWindow(root) }
