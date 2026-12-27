// Uninstall removes NTNH and its launcher. It only deletes what the launcher and the engine under it make, by name, so
// anything else a player keeps in the install folder stays.
package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const appName = "NTNH Launcher"

type option struct{ label, note string }

func main() {
	home := homeDir()
	exe, _ := os.Executable()
	root := findRoot(home, filepath.Dir(exe), os.Args[1:])
	os.Chdir(os.TempDir()) // a folder that a program stands in cannot be removed
	if root == "" {
		say("NTNH is not installed on this computer", "Nothing was removed. If it is on a drive that is not connected, connect it and try again.")
		return
	}
	if moveOut(exe, root) {
		return
	}
	for len(running(root)) > 0 {
		if choose("Close NTNH first", "Still open: "+strings.Join(running(root), ", "), []option{{"Try again", ""}}) != 0 {
			return
		}
	}
	w := worlds(root)
	keep := false
	if len(w) == 0 {
		if choose("Uninstall NTNH?", root, []option{{"Uninstall", ""}}) != 0 {
			return
		}
	} else {
		switch choose("Uninstall NTNH?", root, []option{
			{"Keep my worlds", "Worlds, world backups and screenshots stay in that folder."},
			{"Remove everything", "Also deletes your worlds, for good."},
		}) {
		case 0:
			keep = true
		case 1:
			if choose("Delete your worlds for good?", list(w), []option{{"Delete them", ""}}) != 0 {
				return
			}
		default:
			return
		}
	}
	var left []string
	busy("Uninstalling NTNH", func() { left = uninstall(root, home, keep) })
	switch {
	case len(left) > 0:
		say("Some files could not be removed", list(left)+"\n\nRestart the computer and run this again.")
	case keep:
		say("NTNH is uninstalled", "Your worlds are in "+root)
	default:
		if l, err := os.ReadDir(root); err == nil && len(l) > 0 {
			say("NTNH is uninstalled", "Files that are not from the launcher are still in "+root)
			return
		}
		say("NTNH is uninstalled", "")
	}
}

func list(l []string) string {
	const max = 8
	if len(l) > max {
		return strings.Join(l[:max], "\n") + fmt.Sprintf("\nand %d more", len(l)-max)
	}
	return strings.Join(l, "\n")
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func isInstall(d string) bool {
	return filepath.IsAbs(d) && filepath.Dir(d) != d && exists(filepath.Join(d, "launcher", "state.json"))
}

// findRoot is the install this file is in, or else the one the launcher last wrote down.
func findRoot(home, here string, args []string) string {
	if len(args) == 2 && args[0] == "--root" {
		here = args[1]
	}
	if isInstall(here) {
		return filepath.Clean(here)
	}
	if r := noted(home); isInstall(r) {
		return r
	}
	return ""
}

// noted is the install that the launcher's own data belongs to.
func noted(home string) string {
	var p struct {
		Root string `json:"root"`
	}
	b, err := os.ReadFile(filepath.Join(home, "where.json"))
	if err != nil || json.Unmarshal(b, &p) != nil || p.Root == "" {
		return ""
	}
	return filepath.Clean(p.Root)
}

var instances = []string{"NTNH", "NTNH-Testing"}

func worlds(root string) (l []string) {
	seen := map[string]bool{}
	add := func(dir string) {
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			if e.IsDir() && !seen[e.Name()] {
				seen[e.Name()] = true
				l = append(l, e.Name())
			}
		}
	}
	for _, i := range instances {
		add(filepath.Join(root, "instances", i, ".minecraft", "saves"))
	}
	for _, b := range backups {
		add(filepath.Join(root, b))
	}
	return
}

var backups = []string{"World backups", "World backups (testing)"}

// What the launcher and Freesm Launcher put in the install folder. "launcher" comes last: while it is there, a run that
// was cut off can be done again.
var parts = []string{
	"engine", "java", "assets", "libraries", "meta", "metacache", "cache", "catpacks", "icons", "iconthemes", "themes",
	"translations", "logs", "skins", "accounts.json", "accounts.json.bak", "freesmlauncher.cfg", "prismlauncher.cfg",
	"prismlauncher_update.cfg", "notifications.json", "portable.txt", "MultiMC_nomigrate.txt", "PineconeMC_nomigrate.txt",
	"PolyMC_nomigrate.txt", "Prism Launcher_nomigrate.txt",
}

func uninstall(root, home string, keep bool) (left []string) {
	rm := func(p ...string) {
		q := filepath.Join(p...)
		var err error
		for i := 0; i < 15; i++ { // a program that just closed can hold on to its files for a moment
			if err = os.RemoveAll(q); err == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		if exists(q) {
			left = append(left, q)
		}
	}
	for _, i := range instances {
		d := filepath.Join(root, "instances", i)
		if keep {
			strip(d, []string{".minecraft"}, rm)
			strip(filepath.Join(d, ".minecraft"), []string{"saves", "screenshots"}, rm)
			tidy(filepath.Join(d, ".minecraft", "saves"), filepath.Join(d, ".minecraft", "screenshots"), filepath.Join(d, ".minecraft"), d)
		} else {
			rm(d)
		}
	}
	rm(root, "instances", "instgroups.json")
	tidy(filepath.Join(root, "instances"))
	for _, p := range parts {
		rm(root, p)
	}
	if !keep {
		for _, b := range backups {
			rm(root, b)
		}
	}
	es, _ := os.ReadDir(root)
	for _, e := range es {
		if !e.IsDir() && ownProgram(e.Name()) {
			rm(root, e.Name())
		}
	}
	for _, s := range shortcuts(root) {
		rm(s)
	}
	other := noted(home) // with two installs, the data can belong to the one that stays
	ours := filepath.Base(home) == appName+" Data" && (!isInstall(other) || strings.EqualFold(other, root))
	if ours {
		rm(home, "window")
	}
	if len(left) > 0 {
		return
	}
	rm(root, "launcher")
	tidy(root)
	if ours {
		rm(home)
	}
	return
}

// ownProgram: the launcher, this uninstaller, and what an update of the launcher leaves behind for a moment.
func ownProgram(n string) bool {
	for _, p := range programs {
		if n == p || strings.HasPrefix(n, p+".") && (strings.HasSuffix(n, ".old-launcher") || n == p+".new") {
			return true
		}
	}
	return false
}

// strip empties a folder except for the names to keep. A link is taken away as a link: what it leads to is not ours.
func strip(dir string, keep []string, rm func(...string)) {
	st, err := os.Lstat(dir)
	if err != nil {
		return
	}
	if st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		rm(dir)
		return
	}
	es, _ := os.ReadDir(dir)
next:
	for _, e := range es {
		for _, k := range keep {
			if e.Name() == k {
				continue next
			}
		}
		rm(dir, e.Name())
	}
}

// tidy removes folders that are empty. Others stay.
func tidy(dirs ...string) {
	for _, d := range dirs {
		if l, err := os.ReadDir(d); err == nil && len(l) == 0 {
			os.Remove(d)
		}
	}
}
